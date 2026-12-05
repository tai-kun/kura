package destination

import (
	"slices"
	"sync"

	"github.com/tai-kun/kura/internal/core/port"
)

// Registry manages registered DestinationProvider implementations.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]port.DestinationProvider
}

// NewRegistry creates a Registry pre-populated with the provided DestinationProviders.
func NewRegistry(providers ...port.DestinationProvider) *Registry {
	r := &Registry{
		providers: make(map[string]port.DestinationProvider, len(providers)),
	}
	for _, p := range providers {
		if p != nil {
			r.providers[p.Type()] = p
		}
	}
	return r
}

// Register adds or replaces a DestinationProvider by its type key.
func (r *Registry) Register(p port.DestinationProvider) {
	if p == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.Type()] = p
}

// Get retrieves a DestinationProvider by type key.
func (r *Registry) Get(destType string) (port.DestinationProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[destType]
	return p, ok
}

// List returns all registered DestinationProviders sorted by type key.
func (r *Registry) List() []port.DestinationProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]port.DestinationProvider, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b port.DestinationProvider) int {
		if a.Type() < b.Type() {
			return -1
		}
		if a.Type() > b.Type() {
			return 1
		}
		return 0
	})
	return out
}
