// Package worker provides the outbox worker runtime and event-handler
// registration.
package worker

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

var (
	ErrInvalidHandler   = errors.New("invalid worker handler")
	ErrDuplicateHandler = errors.New("worker handler already registered")
)

type Handler interface {
	Handle(context.Context, outbox.StoredEvent) error
}

type HandlerFunc func(context.Context, outbox.StoredEvent) error

func (handler HandlerFunc) Handle(
	ctx context.Context,
	event outbox.StoredEvent,
) error {
	return handler(ctx, event)
}

type Registry struct {
	mu       sync.RWMutex
	handlers map[string]Handler
}

func NewRegistry() *Registry {
	return &Registry{handlers: make(map[string]Handler)}
}

func (r *Registry) Register(eventType string, handler Handler) error {
	if r == nil {
		return fmt.Errorf("%w: registry is required", ErrInvalidHandler)
	}
	if strings.TrimSpace(eventType) == "" || eventType != strings.TrimSpace(eventType) {
		return fmt.Errorf("%w: event type is required", ErrInvalidHandler)
	}
	if handler == nil {
		return fmt.Errorf("%w: handler is required", ErrInvalidHandler)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.handlers[eventType]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateHandler, eventType)
	}
	r.handlers[eventType] = handler
	return nil
}

func (r *Registry) Handler(eventType string) (Handler, bool) {
	if r == nil {
		return nil, false
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	handler, ok := r.handlers[eventType]
	return handler, ok
}

func (r *Registry) EventTypes() []string {
	if r == nil {
		return nil
	}

	r.mu.RLock()
	defer r.mu.RUnlock()

	eventTypes := make([]string, 0, len(r.handlers))
	for eventType := range r.handlers {
		eventTypes = append(eventTypes, eventType)
	}
	sort.Strings(eventTypes)
	return eventTypes
}

func (r *Registry) Len() int {
	if r == nil {
		return 0
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.handlers)
}
