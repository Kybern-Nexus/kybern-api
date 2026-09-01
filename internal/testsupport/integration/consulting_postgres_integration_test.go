package integration_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestConsultingLeadCaptureAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	service, err := consulting.NewPostgreSQLLeadService(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	input := consulting.SubmitLeadInput{
		FirstName: "Ada", LastName: "Lovelace", Email: "Ada@Example.com", Company: "Analytical Engines",
		Role: "Founder", Message: "We need help designing a reliable consulting platform.", Submission: consultingSubmission(t, 0x31),
	}

	const attempts = 8
	results := make(chan consulting.SubmitLeadResult, attempts)
	errorsChannel := make(chan error, attempts)
	var group sync.WaitGroup
	for range attempts {
		group.Add(1)
		go func() {
			defer group.Done()
			result, submitErr := service.Submit(ctx, input)
			if submitErr != nil {
				errorsChannel <- submitErr
				return
			}
			results <- result
		}()
	}
	group.Wait()
	close(results)
	close(errorsChannel)
	for submitErr := range errorsChannel {
		t.Fatalf("concurrent Submit() error = %v", submitErr)
	}
	var leadID consulting.LeadID
	created, replayed := 0, 0
	for result := range results {
		if leadID == "" {
			leadID = result.Lead.ID
		}
		if result.Lead.ID != leadID {
			t.Fatalf("lead IDs differ: %s and %s", leadID, result.Lead.ID)
		}
		if result.Replayed {
			replayed++
		} else {
			created++
		}
	}
	if created != 1 || replayed != attempts-1 {
		t.Fatalf("created/replayed = %d/%d", created, replayed)
	}

	conflicting := input
	conflicting.Message = "A different request must not reuse the same submission key."
	if _, err := service.Submit(ctx, conflicting); !errors.Is(err, consulting.ErrIdempotencyConflict) {
		t.Fatalf("conflicting Submit() error = %v", err)
	}

	var leads, events int
	var email, payload string
	if err := db.QueryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM consulting.leads),
		(SELECT COUNT(*) FROM shared.outbox_events WHERE event_type='consulting.lead.created.v1'),
		(SELECT normalized_email FROM consulting.leads WHERE id=$1::uuid),
		(SELECT payload::text FROM shared.outbox_events WHERE event_type='consulting.lead.created.v1')`, leadID,
	).Scan(&leads, &events, &email, &payload); err != nil {
		t.Fatal(err)
	}
	if leads != 1 || events != 1 || email != "ada@example.com" || strings.Contains(payload, "Ada") || strings.Contains(payload, "example.com") || strings.Contains(payload, "reliable consulting") {
		t.Fatalf("stored leads/events/email/payload = %d/%d/%s/%s", leads, events, email, payload)
	}
	if _, err := db.Exec(ctx, `CREATE FUNCTION consulting.reject_lead_event_test() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.event_type='consulting.lead.created.v1' THEN RAISE EXCEPTION 'reject test event' USING ERRCODE='23514'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_lead_event_test BEFORE INSERT ON shared.outbox_events FOR EACH ROW EXECUTE FUNCTION consulting.reject_lead_event_test()`); err != nil {
		t.Fatalf("install atomicity test trigger: %v", err)
	}
	rollbackInput := input
	rollbackInput.Email = "rollback@example.com"
	rollbackInput.Submission = consultingSubmission(t, 0x32)
	if _, err := service.Submit(ctx, rollbackInput); !errors.Is(err, consulting.ErrUnavailable) {
		t.Fatalf("rejected event Submit() error = %v", err)
	}
	if _, err := db.Exec(ctx, `DROP TRIGGER reject_lead_event_test ON shared.outbox_events; DROP FUNCTION consulting.reject_lead_event_test()`); err != nil {
		t.Fatalf("remove atomicity test trigger: %v", err)
	}
	var rolledBack int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM consulting.leads WHERE normalized_email='rollback@example.com'`).Scan(&rolledBack); err != nil || rolledBack != 0 {
		t.Fatalf("rolled-back lead count/error = %d/%v", rolledBack, err)
	}
	if _, err := db.Exec(ctx, `UPDATE consulting.leads SET email='other@example.com',normalized_email='other@example.com' WHERE id=$1::uuid`, leadID); !consultingConstraint(err) {
		t.Fatalf("intake mutation error = %v", err)
	}
	if _, err := db.Exec(ctx, `DELETE FROM consulting.leads WHERE id=$1::uuid`, leadID); !consultingConstraint(err) {
		t.Fatalf("lead deletion error = %v", err)
	}
}

func consultingSubmission(t *testing.T, value byte) consulting.SubmissionDigest {
	t.Helper()
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = value
	}
	digest, err := consulting.ParseSubmissionKey(base64.RawURLEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func consultingConstraint(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514"
}
