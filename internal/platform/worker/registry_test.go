package worker

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

func TestRegistryRegistersExactEventTypes(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	handler := HandlerFunc(func(context.Context, outbox.StoredEvent) error {
		return nil
	})

	if err := registry.Register("platform.zeta.v1", handler); err != nil {
		t.Fatalf("register zeta handler: %v", err)
	}
	if err := registry.Register("platform.alpha.v1", handler); err != nil {
		t.Fatalf("register alpha handler: %v", err)
	}

	if got, want := registry.EventTypes(), []string{
		"platform.alpha.v1",
		"platform.zeta.v1",
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	if registry.Len() != 2 {
		t.Fatalf("registry length = %d, want 2", registry.Len())
	}
	if registered, ok := registry.Handler("platform.alpha.v1"); !ok ||
		registered == nil {
		t.Fatal("alpha handler was not returned")
	}
	if _, ok := registry.Handler("platform.missing.v1"); ok {
		t.Fatal("unregistered handler was returned")
	}
}

func TestRegistryRejectsInvalidAndDuplicateHandlers(t *testing.T) {
	t.Parallel()

	handler := HandlerFunc(func(context.Context, outbox.StoredEvent) error {
		return nil
	})
	registry := NewRegistry()

	for _, eventType := range []string{"", " ", " platform.test.v1"} {
		if err := registry.Register(eventType, handler); !errors.Is(
			err,
			ErrInvalidHandler,
		) {
			t.Errorf("register event type %q error = %v", eventType, err)
		}
	}
	if err := registry.Register("platform.test.v1", nil); !errors.Is(
		err,
		ErrInvalidHandler,
	) {
		t.Fatalf("register nil handler error = %v", err)
	}
	if err := registry.Register("platform.test.v1", handler); err != nil {
		t.Fatalf("register handler: %v", err)
	}
	if err := registry.Register(
		"platform.test.v1",
		handler,
	); !errors.Is(err, ErrDuplicateHandler) {
		t.Fatalf("duplicate registration error = %v", err)
	}

	var nilRegistry *Registry
	if err := nilRegistry.Register(
		"platform.test.v1",
		handler,
	); !errors.Is(err, ErrInvalidHandler) {
		t.Fatalf("nil registry error = %v", err)
	}
}
