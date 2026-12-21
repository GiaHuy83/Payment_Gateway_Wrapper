package provider

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"payment-gateway/internal/domain"
)

// Registry is the Factory that resolves PaymentProvider adapters dynamically by name.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]domain.PaymentProvider
}

// NewRegistry creates an empty ProviderRegistry.
func NewRegistry() *Registry {
	return &Registry{
		providers: make(map[string]domain.PaymentProvider),
	}
}

// Register binds a PaymentProvider adapter under its canonical lowercase Name().
func (r *Registry) Register(p domain.PaymentProvider) error {
	if p == nil {
		return fmt.Errorf("cannot register nil provider")
	}
	name := strings.ToLower(strings.TrimSpace(p.Name()))
	if name == "" {
		return fmt.Errorf("provider name cannot be empty")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[name] = p
	return nil
}

// Unregister removes a PaymentProvider adapter from active routing.
func (r *Registry) Unregister(name string) {
	key := strings.ToLower(strings.TrimSpace(name))
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.providers, key)
}

// Get resolves a PaymentProvider adapter by name (case-insensitive).
func (r *Registry) Get(name string) (domain.PaymentProvider, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	r.mu.RLock()
	p, ok := r.providers[key]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q", domain.ErrProviderNotFound, name)
	}
	return p, nil
}

// List returns the sorted list of registered provider names.
func (r *Registry) List() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
