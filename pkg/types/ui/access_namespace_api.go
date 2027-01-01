package ui

import (
	"net/http"
	"slices"

	"github.com/gin-gonic/gin"
)

func validateGrantOwner(state *accessState, ownerType, ownerID, role string) error {
	switch ownerType {
	case anonymousOwner:
		if ownerID != anonymousOwner || role != grantReader {
			return errAccessForbidden
		}
	case "user":
		if _, ok := state.Users[ownerID]; !ok {
			return errAccessNotFound
		}
	case "service":
		if _, ok := state.Services[ownerID]; !ok {
			return errAccessNotFound
		}
	default:
		return errAccessForbidden
	}
	return nil
}

// createAccessNamespace provisions an empty namespace without creating a note.
func (a *accessManager) createAccessNamespace(c *gin.Context) {
	actor := currentActor(c)
	var request struct {
		Namespace string `json:"namespace"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || !validAccessNamespace(request.Namespace) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid namespace"})
		return
	}
	defer a.lockNamespaceWrite(request.Namespace)()
	namespace := accessNamespace{Name: request.Namespace, CreatorID: actor.ID}
	if err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if _, exists := state.Namespaces[namespace.Name]; exists {
			return errAccessConflict
		}
		state.Namespaces[namespace.Name] = namespace
		record(actor, "namespace.create", namespace.Name, namespace.Name)
		return nil
	}); err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusCreated, namespace)
}

// updateNamespaceGrants applies changed checkbox rows in one durable snapshot.
// Unchanged rows and all other principals are untouched.
func (a *accessManager) updateNamespaceGrants(c *gin.Context) {
	actor := currentActor(c)
	var request struct {
		OwnerType   string            `json:"ownerType"`
		OwnerID     string            `json:"ownerId"`
		Permissions map[string]string `json:"permissions"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || len(request.Permissions) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Namespace permissions are required"})
		return
	}
	for name, role := range request.Permissions {
		if !validAccessNamespace(name) || role != "none" && role != grantReader && role != grantWriter {
			c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid namespace permission"})
			return
		}
	}
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		// Validate every row before modifying any of them.
		for name, role := range request.Permissions {
			if _, exists := state.Namespaces[name]; !exists {
				return errAccessNotFound
			}
			checkRole := role
			if role == "none" {
				checkRole = grantReader
			}
			if err := validateGrantOwner(state, request.OwnerType, request.OwnerID, checkRole); err != nil {
				return err
			}
		}
		for name, role := range request.Permissions {
			state.Grants = slices.DeleteFunc(state.Grants, func(grant accessGrant) bool {
				return grant.OwnerType == request.OwnerType && grant.OwnerID == request.OwnerID && grant.Namespace == name
			})
			if role != "none" {
				normalized, _ := normalizeGrantRole(role)
				state.Grants = append(state.Grants, accessGrant{OwnerType: request.OwnerType, OwnerID: request.OwnerID, Namespace: name, Role: normalized})
			}
			record(actor, "grant.set."+role, name, request.OwnerID)
		}
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
