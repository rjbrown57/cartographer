package server

import (
	"crypto/tls"
	"fmt"
	"net"
	"sync"

	"github.com/blevesearch/bleve"
	"github.com/google/uuid"
	"github.com/rjbrown57/cartographer/pkg/log"
	"github.com/rjbrown57/cartographer/pkg/types/backend"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	"github.com/rjbrown57/cartographer/pkg/types/notifier"
	"github.com/rjbrown57/cartographer/pkg/types/ui"
	bolt "go.etcd.io/bbolt"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

type CartographerServerOptions struct {
	ConfigFile string
}

type CartographerServer struct {
	proto.UnimplementedCartographerServer

	Backend      backend.Backend
	Server       *grpc.Server
	Listener     net.Listener
	Notifier     *notifier.Notifier
	Options      *CartographerServerOptions
	WebServer    *ui.CartographerUI
	internalGRPC *internalGRPCTransport

	config  *config.CartographerConfig
	nsCache NSCache
	mu      sync.RWMutex
	// archiveMu prevents writes from crossing the restore commit/cache switch.
	archiveMu  sync.RWMutex
	bleve      bleve.Index
	authorizer *ui.GRPCAuthorizer
}

// AccessDB exposes the backend's existing database handle to HTTP access storage.
func (c *CartographerServer) AccessDB() *bolt.DB {
	if storage, ok := c.Backend.(interface{ AccessDB() *bolt.DB }); ok {
		return storage.AccessDB()
	}
	return nil
}

// AccessAuthorizer exposes the single server-owned access state to the HTTP router.
func (c *CartographerServer) AccessAuthorizer() *ui.GRPCAuthorizer {
	return c.authorizer
}

func (c *CartographerServer) Serve() {
	log.Infof("Staring cartographer server on :%s", c.Listener.Addr().String())
	if err := c.Server.Serve(c.Listener); err != nil {
		log.Fatalf("Failed to Serve %v", err)
	}
}

// Close gracefully shuts down the server and closes the backend
func (c *CartographerServer) Close() error {
	log.Infof("Shutting down cartographer server...")

	if c.internalGRPC != nil {
		c.internalGRPC.close()
	}

	// Gracefully stop the gRPC server
	if c.Server != nil {
		c.Server.GracefulStop()
	}

	// Close the listener
	if c.Listener != nil {
		c.Listener.Close()
	}

	// Close the backend
	if err := c.Backend.Close(); err != nil {
		log.Errorf("Error closing backend: %v", err)
		return err
	}

	if err := c.bleve.Close(); err != nil {
		log.Errorf("Error closing bleve index: %v", err)
		return err
	}

	return nil
}

func NewCartographerServer(o *CartographerServerOptions) *CartographerServer {

	var err error

	conf := config.NewCartographerConfig(o.ConfigFile)
	if conf.ServerConfig.Auth.AdminToken == "" {
		conf.ServerConfig.Auth.AdminToken = conf.ServerConfig.WebConfig.Auth.AdminToken
	}
	if conf.ServerConfig.WebConfig.Auth.AdminToken == "" {
		conf.ServerConfig.WebConfig.Auth.AdminToken = conf.ServerConfig.Auth.AdminToken
	}

	c := CartographerServer{
		Backend:  conf.ServerConfig.Backend.GetBackend(),
		Options:  o,
		Notifier: notifier.NewNotifier(),

		config:  conf,
		nsCache: make(NSCache),
		mu:      sync.RWMutex{},
	}

	mapping := bleve.NewIndexMapping()
	c.bleve, err = bleve.NewMemOnly(mapping)
	if err != nil {
		log.Fatalf("Error creating bleve index: %v", err)
	}

	err = c.Initialize()
	if err != nil {
		log.Fatalf("%s", err)
	}

	c.Listener, err = net.Listen("tcp", fmt.Sprintf("%s:%d", conf.ServerConfig.Address, conf.ServerConfig.Port))
	if err != nil {
		log.Fatalf("Unable to get listener on %d", conf.ServerConfig.Port)
	}

	internalToken := uuid.NewString()
	serverOptions := []grpc.ServerOption{}
	// Keep the one access store even when the public gRPC bypass is enabled.
	c.authorizer, err = ui.NewGRPCAuthorizer(&conf.ServerConfig, c.AccessDB(), internalToken)
	if err != nil {
		log.Fatalf("Unable to load access state: %s", err)
	}
	if conf.ServerConfig.Auth.DisableReadAuth {
		log.Warnf("Data read authentication is disabled; all data is publicly readable")
	}
	if conf.ServerConfig.Auth.DisableGRPCAuth {
		log.Warnf("gRPC authentication is disabled; use this setting only on a trusted local instance")
	} else {
		serverOptions = append(serverOptions, grpc.UnaryInterceptor(grpcAuthInterceptor(c.authorizer, conf.ServerConfig.Auth.DisableReadAuth)))
		if !conf.ServerConfig.Auth.DisableReadAuth {
			serverOptions = append(serverOptions, grpc.StreamInterceptor(grpcReadStreamInterceptor(c.authorizer)))
		}
	}
	// Start the private HTTP transport before adding TLS to the public listener.
	c.internalGRPC, err = newInternalGRPCTransport(&c, internalToken, serverOptions...)
	if err != nil {
		log.Fatalf("Unable to start internal gRPC transport: %s", err)
	}
	if conf.ServerConfig.TLS.CertFile != "" || conf.ServerConfig.TLS.KeyFile != "" {
		cert, certErr := tls.LoadX509KeyPair(conf.ServerConfig.TLS.CertFile, conf.ServerConfig.TLS.KeyFile)
		if certErr != nil {
			log.Fatalf("Unable to load gRPC TLS certificate: %s", certErr)
		}
		serverOptions = append(serverOptions, grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})))
	}
	c.Server = grpc.NewServer(serverOptions...)

	c.WebServer = ui.NewCartographerUI(&conf.ServerConfig, c.internalGRPC.client, &c)

	// handle this better :0)
	go c.WebServer.Serve()

	proto.RegisterCartographerServer(c.Server, &c)

	return &c
}
