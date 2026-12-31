package ui

import proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"

func validAccessNamespace(name string) bool {
	normalized, err := proto.GetNamespace(name)
	return err == nil && name != "" && normalized == name && name != adminNamespace
}

// registerDataNamespaces discovers existing collections from the data store.
// This also makes v2 note collections available in the v3 grant editor.
func registerDataNamespaces(state *accessState, names []string) bool {
	changed := false
	for _, name := range names {
		if !validAccessNamespace(name) {
			continue
		}
		if _, exists := state.Namespaces[name]; !exists {
			state.Namespaces[name] = accessNamespace{Name: name}
			changed = true
		}
	}
	return changed
}

// KnownNamespaces returns a copy of the durable namespace registry.
func (a *GRPCAuthorizer) KnownNamespaces() []string {
	if a == nil || a.store == nil {
		return nil
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	names := make([]string, 0, len(a.store.state.Namespaces))
	for name := range a.store.state.Namespaces {
		if validAccessNamespace(name) {
			names = append(names, name)
		}
	}
	return names
}

// RegisterNamespace preserves namespaces written through the trusted local
// gRPC bypass, even after their last note is removed.
func (a *GRPCAuthorizer) RegisterNamespace(name string) error {
	if a == nil || a.store == nil {
		return nil
	}
	return a.store.registerNamespace(name)
}

// registerNamespace stores an independent namespace resource.
func (s *accessStore) registerNamespace(name string) error {
	if !validAccessNamespace(name) {
		return nil
	}
	s.mu.RLock()
	_, exists := s.state.Namespaces[name]
	s.mu.RUnlock()
	if exists {
		return nil
	}
	return s.mutateAccessState(func(state *accessState) error {
		if _, exists := state.Namespaces[name]; !exists {
			state.Namespaces[name] = accessNamespace{Name: name}
		}
		return nil
	})
}
