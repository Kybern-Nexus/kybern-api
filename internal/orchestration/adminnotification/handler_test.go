package adminnotification

import (
	"encoding/json"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestDecodeOperationalEvents(t *testing.T) {
	valid := outbox.StoredEvent{ID: uuid.NewString(), Event: outbox.Event{Type: EventTypes[0], Source: "kybern-api/academy", Version: 1, OccurredAt: time.Now(), Payload: json.RawMessage(`{"curriculumVersionId":"` + uuid.NewString() + `"}`)}}
	if d, _, err := decode(valid); err != nil || d.kind != "curriculum_submitted" {
		t.Fatalf("valid: %+v %v", d, err)
	}
	for _, mutate := range []func(*outbox.StoredEvent){func(e *outbox.StoredEvent) { e.Source = "other" }, func(e *outbox.StoredEvent) { e.Version = 2 }, func(e *outbox.StoredEvent) { e.ID = "invalid" }, func(e *outbox.StoredEvent) { e.Payload = []byte(`{}`) }, func(e *outbox.StoredEvent) { e.Payload = []byte(`{} {}`) }, func(e *outbox.StoredEvent) { e.Type = "academy.assignment.graded.v1" }} {
		e := valid
		mutate(&e)
		if _, _, err := decode(e); err == nil {
			t.Fatalf("accepted invalid event: %+v", e.Event)
		}
	}
	irrelevant := valid
	irrelevant.Type = EventTypes[3]
	irrelevant.Source = "identity"
	irrelevant.Payload = []byte(`{"operation":"login","outcome":"success"}`)
	if d, _, err := decode(irrelevant); err != nil || d.kind != "" {
		t.Fatalf("projected unrelated security audit: %+v %v", d, err)
	}
}
