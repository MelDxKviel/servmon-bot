package target

import (
	"fmt"
	"sort"
	"sync"
)

// Registry is the immutable-at-runtime set of monitored hosts.
type Registry struct {
	mu      sync.RWMutex
	targets map[string]Client
	ordered []string
}

// NewRegistry validates and indexes clients.
func NewRegistry(clients ...Client) (*Registry, error) {
	r := &Registry{targets: make(map[string]Client)}
	for _, client := range clients {
		if client == nil || client.ID() == "" {
			return nil, fmt.Errorf("target ID cannot be empty")
		}
		if _, exists := r.targets[client.ID()]; exists {
			return nil, fmt.Errorf("duplicate target ID %q", client.ID())
		}
		r.targets[client.ID()] = client
		r.ordered = append(r.ordered, client.ID())
	}
	if len(r.targets) == 0 {
		return nil, fmt.Errorf("at least one target is required")
	}
	sort.Strings(r.ordered)
	return r, nil
}

// Get returns a target by stable ID.
func (r *Registry) Get(id string) (Client, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.targets[id]
	return t, ok
}

// Default returns the first target by ID.
func (r *Registry) Default() Client {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.targets[r.ordered[0]]
}

// All returns clients in stable ID order.
func (r *Registry) All() []Client {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Client, 0, len(r.ordered))
	for _, id := range r.ordered {
		out = append(out, r.targets[id])
	}
	return out
}

func (r *Registry) Len() int { r.mu.RLock(); defer r.mu.RUnlock(); return len(r.targets) }
