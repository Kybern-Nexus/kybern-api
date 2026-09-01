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

func TestConsultingAdministrationAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	capture, err := consulting.NewPostgreSQLLeadService(db)
	if err != nil {
		t.Fatal(err)
	}
	administration, err := consulting.NewPostgreSQLAdministrationService(db, consultingAllowAll{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	created, err := capture.Submit(ctx, consulting.SubmitLeadInput{
		FirstName: "Grace", LastName: "Hopper", Email: "grace@example.com", Company: "Compiler Co",
		Role: "CTO", Message: "We need a secure delivery and platform consulting engagement.", Submission: consultingSubmission(t, 0x41),
	})
	if err != nil {
		t.Fatalf("capture lead: %v", err)
	}
	actor := consulting.UserID("65000000-0000-4000-8000-000000000201")
	candidates := []consulting.UserID{
		"65000000-0000-4000-8000-000000000202",
		"65000000-0000-4000-8000-000000000203",
	}
	assignmentResults := make(chan consulting.Lead, len(candidates))
	assignmentErrors := make(chan error, len(candidates))
	for index := range candidates {
		candidate := candidates[index]
		go func() {
			value, assignErr := administration.Assign(ctx, consulting.AssignLeadInput{
				ActorID: actor, LeadID: created.Lead.ID, AssignedTo: &candidate,
				Reason: "Competing discovery ownership claim.", ExpectedVersion: 1,
			})
			if assignErr != nil {
				assignmentErrors <- assignErr
				return
			}
			assignmentResults <- value
		}()
	}
	var lead consulting.Lead
	for range candidates {
		select {
		case value := <-assignmentResults:
			if lead.ID != "" {
				t.Fatal("both concurrent assignments succeeded")
			}
			lead = value
		case assignErr := <-assignmentErrors:
			if !errors.Is(assignErr, consulting.ErrConcurrentUpdate) {
				t.Fatalf("competing assignment error = %v", assignErr)
			}
		}
	}
	if lead.Version != 2 || lead.AssignedTo == nil {
		t.Fatalf("winning assignment = %+v", lead)
	}
	assignee := *lead.AssignedTo
	if _, err := administration.Assign(ctx, consulting.AssignLeadInput{
		ActorID: actor, LeadID: created.Lead.ID, AssignedTo: nil,
		Reason: "Stale unassignment.", ExpectedVersion: 1,
	}); !errors.Is(err, consulting.ErrConcurrentUpdate) {
		t.Fatalf("stale assignment error = %v", err)
	}
	note, err := administration.AddNote(ctx, consulting.AddLeadNoteInput{
		ActorID: actor, LeadID: created.Lead.ID, Body: "Discovery call requested for Tuesday afternoon.",
	})
	if err != nil || note.Body == "" {
		t.Fatalf("append note = %+v, %v", note, err)
	}

	transitions := []consulting.LeadStatus{
		consulting.LeadStatusContacted,
		consulting.LeadStatusQualified,
		consulting.LeadStatusProposalSent,
		consulting.LeadStatusWon,
	}
	version := int64(2)
	for _, status := range transitions {
		lead, err = administration.ChangeStatus(ctx, consulting.ChangeLeadStatusInput{
			ActorID: actor, LeadID: created.Lead.ID, Status: status,
			Reason: "Verified lifecycle progression.", ExpectedVersion: version,
		})
		if err != nil {
			t.Fatalf("move lead to %s: %v", status, err)
		}
		version++
		if lead.Version != version || lead.Status != status {
			t.Fatalf("lead after %s = %+v", status, lead)
		}
	}
	if lead.ClosedAt == nil {
		t.Fatal("won lead has no closed timestamp")
	}
	if _, err := administration.ChangeStatus(ctx, consulting.ChangeLeadStatusInput{
		ActorID: actor, LeadID: created.Lead.ID, Status: consulting.LeadStatusContacted,
		Reason: "Won is terminal.", ExpectedVersion: version,
	}); !errors.Is(err, consulting.ErrInvalidTransition) {
		t.Fatalf("terminal transition error = %v", err)
	}

	status := consulting.LeadStatusWon
	page, err := administration.List(ctx, actor, consulting.LeadFilters{Status: &status, AssignedTo: &assignee, Limit: 20})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].ID != created.Lead.ID {
		t.Fatalf("filtered page = %+v, %v", page, err)
	}
	detail, err := administration.Detail(ctx, actor, created.Lead.ID)
	if err != nil || len(detail.Assignments) != 1 || len(detail.Statuses) != len(transitions) || len(detail.Notes) != 1 {
		t.Fatalf("lead detail = %+v, %v", detail, err)
	}
	if _, err := db.Exec(ctx, `UPDATE consulting.lead_notes SET body='Mutated activity text.' WHERE id=$1::uuid`, detail.Notes[0].ID); !consultingConstraint(err) {
		t.Fatalf("note mutation error = %v", err)
	}
	if _, err := db.Exec(ctx, `DELETE FROM consulting.lead_assignment_history WHERE id=$1::uuid`, detail.Assignments[0].ID); !consultingConstraint(err) {
		t.Fatalf("assignment history deletion error = %v", err)
	}
	if _, err := db.Exec(ctx, `DELETE FROM consulting.lead_status_history WHERE id=$1::uuid`, detail.Statuses[0].ID); !consultingConstraint(err) {
		t.Fatalf("status history deletion error = %v", err)
	}

	var statusEvents int
	var eventPayloads string
	if err := db.QueryRow(ctx, `SELECT COUNT(*),COALESCE(string_agg(payload::text,' '),'')
		FROM shared.outbox_events WHERE event_type='consulting.lead.status_changed.v1'`).Scan(&statusEvents, &eventPayloads); err != nil {
		t.Fatal(err)
	}
	if statusEvents != len(transitions) || strings.Contains(eventPayloads, "grace@example.com") || strings.Contains(eventPayloads, "Verified lifecycle") {
		t.Fatalf("status events/payloads = %d/%s", statusEvents, eventPayloads)
	}

	if _, err := db.Exec(ctx, `CREATE FUNCTION consulting.reject_status_event_test() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.event_type='consulting.lead.status_changed.v1' THEN RAISE EXCEPTION 'reject status test event' USING ERRCODE='23514'; END IF; RETURN NEW; END $$; CREATE TRIGGER reject_status_event_test BEFORE INSERT ON shared.outbox_events FOR EACH ROW EXECUTE FUNCTION consulting.reject_status_event_test()`); err != nil {
		t.Fatal(err)
	}
	reopened, err := capture.Submit(ctx, consulting.SubmitLeadInput{
		FirstName: "Linus", LastName: "Torvalds", Email: "linus@example.com", Company: "Kernel Co",
		Role: "Founder", Message: "We need help planning a reliable infrastructure engagement.", Submission: consultingSubmission(t, 0x42),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := administration.ChangeStatus(ctx, consulting.ChangeLeadStatusInput{
		ActorID: actor, LeadID: reopened.Lead.ID, Status: consulting.LeadStatusContacted,
		Reason: "This transaction must roll back.", ExpectedVersion: 1,
	}); !errors.Is(err, consulting.ErrUnavailable) {
		t.Fatalf("rejected event transition error = %v", err)
	}
	if _, err := db.Exec(ctx, `DROP TRIGGER reject_status_event_test ON shared.outbox_events; DROP FUNCTION consulting.reject_status_event_test()`); err != nil {
		t.Fatal(err)
	}
	rolledBack, err := administration.Detail(ctx, actor, reopened.Lead.ID)
	if err != nil || rolledBack.Lead.Status != consulting.LeadStatusNew || rolledBack.Lead.Version != 1 || len(rolledBack.Statuses) != 0 {
		t.Fatalf("rolled-back lifecycle = %+v, %v", rolledBack, err)
	}
}

type consultingAllowAll struct{}

func (consultingAllowAll) HasPermission(context.Context, consulting.UserID, string) (bool, error) {
	return true, nil
}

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
