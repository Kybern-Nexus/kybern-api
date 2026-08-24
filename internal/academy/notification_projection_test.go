package academy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const projectionTestID = "a1000000-0000-4000-8000-000000000001"

func TestNotificationProjectionCoversEveryRegisteredEvent(t *testing.T) {
	payload := map[string]any{"operation": "fixture", "actorId": projectionTestID, "applicationId": projectionTestID, "enrollmentId": projectionTestID, "billingEventId": projectionTestID, "cohortId": projectionTestID, "courseId": projectionTestID, "userId": projectionTestID, "assignmentId": projectionTestID, "previousAssignmentId": projectionTestID, "instructorUserId": projectionTestID, "curriculumVersionId": projectionTestID, "sourceCurriculumVersionId": projectionTestID, "curriculumReviewId": projectionTestID, "classSessionId": projectionTestID, "curriculumWeekId": projectionTestID, "sessionRecordingId": projectionTestID, "attendanceRecordId": projectionTestID, "academyAssignmentId": projectionTestID, "assignmentSubmissionId": projectionTestID, "assignmentRevisionId": projectionTestID, "assignmentGradeId": projectionTestID, "labId": projectionTestID, "labSubmissionId": projectionTestID, "labRevisionId": projectionTestID, "labReviewId": projectionTestID, "labWinnerId": projectionTestID, "discussionThreadId": projectionTestID, "discussionReplyId": projectionTestID, "discussionReactionId": projectionTestID, "discussionEndorsementId": projectionTestID, "capstoneId": projectionTestID, "capstoneRevisionId": projectionTestID, "capstoneReviewId": projectionTestID, "graduationId": projectionTestID, "alumniProfileId": projectionTestID}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	for _, eventType := range NotificationEventTypes {
		t.Run(eventType, func(t *testing.T) {
			db := &projectionDatabaseStub{}
			handler, err := NewNotificationProjectionHandler(db)
			if err != nil {
				t.Fatal(err)
			}
			event := outbox.StoredEvent{ID: projectionTestID, Event: outbox.Event{Type: eventType, Version: 1, Source: "kybern-api/academy", Subject: projectionTestID, Payload: encoded, OccurredAt: time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)}}
			if err := handler.Handle(context.Background(), event); err != nil {
				t.Fatalf("Handle() error = %v", err)
			}
			wantCalls := 1
			if eventType == AcademyDiscussionReplyCreatedEventType {
				wantCalls = 2
			}
			if len(db.queries) != wantCalls {
				t.Fatalf("projection calls = %d, want %d", len(db.queries), wantCalls)
			}
			for _, query := range db.queries {
				if !strings.Contains(query, "ON CONFLICT (source_event_id,recipient_user_id,kind,subject_id) DO NOTHING") || !strings.Contains(query, "notification_preferences") {
					t.Fatalf("projection query lacks replay/preference boundary: %s", query)
				}
			}
		})
	}
}

func TestNotificationProjectionResolvesReplyReactionParentThread(t *testing.T) {
	payload, err := json.Marshal(map[string]any{"operation": "discussion_reaction_set", "actorId": projectionTestID, "courseId": projectionTestID, "discussionReplyId": projectionTestID, "discussionReactionId": projectionTestID})
	if err != nil {
		t.Fatal(err)
	}
	db := &projectionDatabaseStub{}
	handler, err := NewNotificationProjectionHandler(db)
	if err != nil {
		t.Fatal(err)
	}
	event := outbox.StoredEvent{ID: projectionTestID, Event: outbox.Event{Type: AcademyDiscussionReactionSetEventType, Version: 1, Source: "kybern-api/academy", Subject: projectionTestID, Payload: payload, OccurredAt: time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC)}}
	if err := handler.Handle(context.Background(), event); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if db.queryRows != 1 || len(db.queries) != 1 {
		t.Fatalf("parent lookups/inserts = %d/%d", db.queryRows, len(db.queries))
	}
}

type projectionDatabaseStub struct {
	queries   []string
	queryRows int
}

func (stub *projectionDatabaseStub) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	stub.queries = append(stub.queries, sql)
	return pgconn.CommandTag{}, nil
}
func (*projectionDatabaseStub) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, nil
}
func (stub *projectionDatabaseStub) QueryRow(context.Context, string, ...any) pgx.Row {
	stub.queryRows++
	return projectionRowStub{}
}

type projectionRowStub struct{}

func (projectionRowStub) Scan(destinations ...any) error {
	for _, destination := range destinations {
		if value, ok := destination.(*string); ok {
			*value = projectionTestID
		}
	}
	return nil
}
