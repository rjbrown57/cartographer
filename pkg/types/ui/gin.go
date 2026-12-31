package ui

import (
	bolt "go.etcd.io/bbolt"
	"html/template"
	"net/http"
	"os"
	"strings"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	dto "github.com/prometheus/client_model/go"
	"github.com/rjbrown57/cartographer/pkg/log"
	"github.com/rjbrown57/cartographer/pkg/types/backend"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	"github.com/rjbrown57/cartographer/web"

	// Swagger
	docs "github.com/rjbrown57/cartographer/pkg/types/ui/docs"
)

// Namespace-labelled metric samples obey data visibility, while instance-level
// operational metrics remain available to authenticated scrapers.
func prometheusHandler(access *accessManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := currentActor(c)
		gatherer := prometheus.GathererFunc(func() ([]*dto.MetricFamily, error) {
			families, err := prometheus.DefaultGatherer.Gather()
			if err != nil {
				return families, err
			}
			for _, family := range families {
				visible := make([]*dto.Metric, 0, len(family.Metric))
				for _, metric := range family.Metric {
					allowed := true
					for _, label := range metric.Label {
						if label.GetName() == "namespace" && !access.canRead(actor, label.GetValue()) {
							allowed = false
							break
						}
					}
					if allowed {
						visible = append(visible, metric)
					}
				}
				family.Metric = visible
			}
			result := make([]*dto.MetricFamily, 0, len(families))
			for _, family := range families {
				if len(family.Metric) > 0 {
					result = append(result, family)
				}
			}
			return result, nil
		})
		promhttp.HandlerFor(gatherer, promhttp.HandlerOpts{}).ServeHTTP(c.Writer, c.Request)
	}
}

func healthzFunc() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.String(http.StatusOK, "%s", "ok")
	}
}

// @title Cartographer Swagger API
// @version 1.0
// @description Cartographer Swagger API
// @termsOfService http://swagger.io/terms/

// @contact.name API Support
// @contact.url https://github.com/rjbrown57/cartographer
// @contact.email rjbrown57@gmail.com

// @BasePath /v1
// @schemes http,https

var excludePaths = []string{"/healthz", "/metrics", "/v1/ping", "/v1/admin/export"}

// NewGinServer constructs the HTTP router with optional server-coordinated archive operations.
func NewGinServer(carto *client.CartographerClient, o *config.WebConfig, archives ...backend.ArchiveService) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)

	g := gin.New()
	auth := newAdminAuthenticator(o)
	var accessDB *bolt.DB
	var access *accessManager
	var err error
	if len(archives) > 0 {
		if provider, ok := archives[0].(interface{ AccessAuthorizer() *GRPCAuthorizer }); ok {
			if authorizer := provider.AccessAuthorizer(); authorizer != nil {
				// HTTP mutations and gRPC audits must serialize on the same state snapshot.
				access = newAccessManagerWithStore(o, authorizer.store, authorizer.authenticator)
			}
		}
		if provider, ok := archives[0].(interface{ AccessDB() *bolt.DB }); ok {
			accessDB = provider.AccessDB()
		}
	}
	if access == nil {
		access, err = newAccessManager(o, accessDB)
		if err != nil {
			log.Fatalf("Unable to load HTTP access state: %s", err)
		}
	}

	g.Use(gin.LoggerWithConfig(gin.LoggerConfig{
		Skip: GetSkipper(),
	}), SiteNameMiddleware(o.SiteName),
		TrackingMiddleware(),
		gin.Recovery(),
		gzip.Gzip(gzip.DefaultCompression,
			gzip.WithExcludedPaths(excludePaths)))

	g.SetHTMLTemplate(template.Must(template.ParseFS(web.HtmlFS, "html/*")))
	g.StaticFS("/scripts/", http.FS(web.GetJSFS()))
	g.StaticFS("/styles/", http.FS(web.GetCSSFS()))

	// https://github.com/gin-gonic/gin/issues/2809
	// https://github.com/gin-gonic/gin/blob/master/docs/doc.md#dont-trust-all-proxies
	err = g.SetTrustedProxies([]string{"127.0.0.1", "192.168.1.2", "10.0.0.0/8"})
	if err != nil {
		log.Fatalf("%s", err)
	}

	SwaggerConfig(o)

	// Swagger docs
	g.GET("/docs/*any", swaggerFunc())
	g.GET("/swagger-ui/*any", swaggerFunc())
	g.GET("/swagger/*any", swaggerFunc())

	// handle unknown routes with 404
	g.NoRoute(NoRouteFunc())

	// Healthz and Metrics
	g.GET("/healthz", healthzFunc())
	g.GET("/metrics", access.requireDataReader(false), prometheusHandler(access))

	// Global favicon route - browsers automatically request this
	g.GET("/favicon.ico", faviconFunc())

	var archiveService backend.ArchiveService
	if len(archives) > 0 {
		archiveService = archives[0]
	}
	g.GET("/v1/admin/export", access.requireAccessAdmin(), exportFunc(archiveService))
	g.POST("/v1/admin/import", access.requireAccessAdmin(), func(c *gin.Context) {
		access.store.mu.Lock()
		defer access.store.mu.Unlock()
		c.Next()
		if c.Writer.Status() < 400 {
			if err := access.store.reloadLocked(); err != nil {
				log.Errorf("Unable to reload access state after import: %v", err)
			}
		}
	}, importFunc(archiveService))

	// Json Endpoints
	g.GET("/v1/ping", pingFunc(carto))
	g.GET("/v1/get", access.requireDataReader(true), access.requireNamespaceReader(), getFunc(carto))
	g.GET("/v1/get/tags", access.requireDataReader(true), access.requireNamespaceReader(), getTagsFunc(carto))
	g.GET("/v1/get/namespaces", access.requireDataReader(true), getNamespacesFunc(carto, access))
	g.GET("/v1/get/tags/:tag", access.requireDataReader(true), access.requireNamespaceReader(), getByTagsFunc(carto))
	g.POST("/v1/notes", access.requireNoteWriter(carto), postNotesFunc(carto))
	g.DELETE("/v1/notes", access.requireNoteWriter(carto), deleteNotesFunc(carto))
	g.POST("/v1/admin/namespaces", access.requireAccessAdmin(), access.createAccessNamespace)
	g.DELETE("/v1/admin/namespaces/:namespace", access.requireNamespaceDelete(), deleteNamespacesFunc(carto))
	g.GET("/v1/admin/session", access.getAccessSession)
	g.POST("/v1/admin/session", func(c *gin.Context) {
		if access.hasUsers() {
			c.JSON(http.StatusForbidden, gin.H{"message": "Bootstrap token is no longer accepted"})
			return
		}
		postAdminSessionFunc(auth)(c)
	})
	g.DELETE("/v1/admin/session", access.logoutAccess)
	g.GET("/v1/access/session", access.getAccessSession)
	g.GET("/v1/access/can-write", access.getNamespaceWritePermission)
	g.POST("/v1/access/session", access.loginAccess)
	g.DELETE("/v1/access/session", access.logoutAccess)
	g.POST("/v1/access/bootstrap", access.bootstrapAccess)
	g.GET("/v1/access/state", access.getAccessState)
	g.POST("/v1/access/password", access.requireSignedIn(), access.changeAccessPassword)
	g.POST("/v1/access/users", access.requireAccessAdmin(), access.createAccessUser)
	g.PATCH("/v1/access/users/:id", access.requireAccessAdmin(), access.updateAccessUser)
	g.DELETE("/v1/access/users/:id", access.requireAccessAdmin(), access.deleteAccessUser)
	g.POST("/v1/access/users/:id/password", access.requireAccessAdmin(), access.resetAccessPassword)
	g.DELETE("/v1/access/users/:id/keys", access.requireAccessAdmin(), access.revokeAccessUserKeys)
	g.GET("/v1/access/services", access.requireAccessAdmin(), access.listAccessServices)
	g.POST("/v1/access/services", access.requireAccessAdmin(), access.createAccessService)
	g.DELETE("/v1/access/services/:id", access.requireAccessAdmin(), access.deleteAccessService)
	g.POST("/v1/access/services/:id/keys", access.requireAccessAdmin(), access.issueAccessServiceKey)
	g.DELETE("/v1/access/services/:id/keys/:keyId", access.requireAccessAdmin(), access.revokeAccessServiceKey)
	g.PUT("/v1/access/grants", access.requireAccessAdmin(), access.updateNamespaceGrants)
	g.POST("/v1/access/grants", access.requireAccessAdmin(), access.addAccessGrant)
	g.DELETE("/v1/access/grants", access.requireAccessAdmin(), access.deleteAccessGrant)
	g.POST("/v1/access/keys", access.requireSignedIn(), access.issueAccessKey)
	g.DELETE("/v1/access/keys/:id", access.requireSignedIn(), access.revokeAccessKey)
	g.GET("/v1/admin/templates", access.requireDataReader(false), getTemplatesFunc(carto))
	g.POST("/v1/admin/templates", access.requireTemplateWriter(), postTemplatesFunc(carto))
	g.DELETE("/v1/admin/templates/:id", access.requireTemplateWriter(), deleteTemplatesFunc(carto))
	g.GET("/v1/about", access.requireDataReader(false), aboutFunc(o.SiteName))

	// HTML Endpoints
	g.GET("/", reactDesktopPageFunc(o.SiteName))
	g.GET("/mobile", reactMobilePageFunc(o.SiteName))
	g.GET("/note", reactNotePageFunc(o.SiteName))
	return g
}

func NoRouteFunc() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{"status": http.StatusNotFound, "message": "Page not found"})
	}
}

func GetSkipper() func(c *gin.Context) bool {
	return func(c *gin.Context) bool {
		// Exact Path Matches
		switch c.Request.URL.Path {
		case "/healthz", "/metrics", "/v1/ping":
			return true
		}

		// Prefix Matches
		if strings.HasPrefix(c.Request.URL.Path, "/scripts") || strings.HasPrefix(c.Request.URL.Path, "/styles") {
			return true
		}

		return false
	}
}

func SwaggerConfig(_ *config.WebConfig) {
	swaggerHost := os.Getenv("SWAGGER_HOST")
	docs.SwaggerInfo.Host = swaggerHost

	swaggerScheme := os.Getenv("SWAGGER_SCHEME")
	if swaggerScheme != "" {
		docs.SwaggerInfo.Schemes = []string{swaggerScheme}
		return
	}

	docs.SwaggerInfo.Schemes = []string{}
}
