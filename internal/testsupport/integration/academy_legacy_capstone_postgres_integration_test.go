package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestLegacyCapstoneImportAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := db.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	auth := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	importGraph := func(ctx context.Context, tx database.Transaction, g academy.LegacyCapstoneGraph) error {
		return academy.ImportLegacyCapstone(ctx, tx, g, legacyCapstoneReviewerLookup{users: users})
	}
	createWorkflowUserWithStatus(t, ctx, users, capstoneLearnerUserID, "legacy-graduate@example.test", base.Add(time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, auth, base)
	clock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	applications, err := academy.NewApplicationEnrollmentService(academy.NewPostgreSQLApplicationEnrollmentStore(pool), postgresWorkflowIdentity{users: users, authorization: auth}, &concurrentAcademyIDs{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := applications.SubmitApplication(ctx, workflowSubmissionInput(capstoneLearnerUserID, cohort.ID, course.ID))
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute)
	_, pending, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{ApplicationID: submission.Application.ID, BillingEventID: capstoneBillingEvent, PayerUserID: academy.UserID(capstoneLearnerUserID), PaidAt: clock.now})
	if err != nil {
		t.Fatal(err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, pending, clock.now.Add(time.Minute))
	makeGraph := func() academy.LegacyCapstoneGraph {
		c, err := academy.NewCapstone("d1000000-0000-4000-8000-000000000001", active, academy.CapstoneDraft{Title: "Cohort one capstone", Description: "Historical learning project", RepositoryURL: "https://github.com/example/legacy"}, active.UpdatedAt.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		r, err := c.Submit("d1000000-0000-4000-8000-000000000002", c.CreatedAt)
		if err != nil {
			t.Fatal(err)
		}
		review, err := c.Review("d1000000-0000-4000-8000-000000000003", academy.UserID(academyAdminUserID), academy.CapstoneReviewApproved, "Source approval evidence verified", c.UpdatedAt, c.UpdatedAt.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		c.Revisions, c.Reviews = []academy.CapstoneRevision{r}, []academy.CapstoneReview{review}
		d := academy.Graduation{ID: "d1000000-0000-4000-8000-000000000004", CapstoneID: c.ID, RevisionID: r.ID, EnrollmentID: active.ID, CohortID: active.CohortID, CourseID: active.CourseID, UserID: active.UserID, ApprovedByUserID: review.ReviewerUserID, ApprovedAt: review.DecidedAt}
		a := academy.AlumniProfile{ID: "d1000000-0000-4000-8000-000000000005", GraduationID: d.ID, EnrollmentID: active.ID, CohortID: active.CohortID, CourseID: active.CourseID, UserID: active.UserID, Slug: "cohort-one-original-slug", DisplayName: "Historical Graduate", CohortName: cohort.Name, CourseName: course.Name, CapstoneTitle: c.Title, CapstoneDescription: c.Description, RepositoryURL: c.RepositoryURL, Status: academy.AlumniProfilePublished, CreatedAt: d.ApprovedAt.Add(time.Minute), UpdatedAt: d.ApprovedAt.Add(time.Minute)}
		return academy.LegacyCapstoneGraph{Capstone: c, Graduation: &d, Alumni: &a, ExpectedEnrollmentUpdatedAt: active.UpdatedAt}
	}
	var initialEvents int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM shared.outbox_events`).Scan(&initialEvents); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback verification")
	for name, mutate := range map[string]func(*academy.LegacyCapstoneGraph){
		"stale enrollment": func(g *academy.LegacyCapstoneGraph) {
			g.ExpectedEnrollmentUpdatedAt = g.ExpectedEnrollmentUpdatedAt.Add(-time.Second)
		},
		"unknown approver": func(g *academy.LegacyCapstoneGraph) {
			g.Capstone.Reviews[0].ReviewerUserID = "d2000000-0000-4000-8000-000000000099"
			g.Graduation.ApprovedByUserID = g.Capstone.Reviews[0].ReviewerUserID
		},
		"wrong canonical course": func(g *academy.LegacyCapstoneGraph) { g.Alumni.CourseName = "Wrong course" },
	} {
		t.Run(name, func(t *testing.T) {
			g := makeGraph()
			mutate(&g)
			err := pool.WithinTransaction(ctx, func(tx database.Transaction) error { return importGraph(ctx, tx, g) })
			if err == nil {
				t.Fatal("unsafe import succeeded")
			}
		})
	}
	assertNoImport := func() {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM academy.capstones)+(SELECT count(*) FROM academy.capstone_revisions)+(SELECT count(*) FROM academy.capstone_reviews)+(SELECT count(*) FROM academy.graduations)+(SELECT count(*) FROM academy.alumni_profiles)`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("partial import remains: %d %v", count, err)
		}
		e, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).FindEnrollment(ctx, active.ID)
		if err != nil || e.Status != academy.EnrollmentStatusActive || !e.UpdatedAt.Equal(active.UpdatedAt) {
			t.Fatalf("rollback changed enrollment: %+v %v", e, err)
		}
	}
	assertNoImport()
	t.Run("payment lock blocks historical graduation", func(t *testing.T) {
		err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `INSERT INTO academy.enrollment_payment_locks(id,enrollment_id,installment_id,locked_at,created_at,updated_at) VALUES('d3000000-0000-4000-8000-000000000001',$1::uuid,'d3000000-0000-4000-8000-000000000002',$2,$2,$2)`, active.ID, active.UpdatedAt); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE academy.enrollments SET payment_lock_id='d3000000-0000-4000-8000-000000000001' WHERE id=$1::uuid`, active.ID); err != nil {
				return err
			}
			if err := importGraph(ctx, tx, makeGraph()); !errors.Is(err, academy.ErrCapstoneConflict) {
				t.Fatalf("locked import: %v", err)
			}
			return rollback
		})
		if !errors.Is(err, rollback) {
			t.Fatal(err)
		}
	})
	t.Run("private approval does not publish", func(t *testing.T) {
		g := makeGraph()
		g.Alumni = nil
		err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := importGraph(ctx, tx, g); err != nil {
				return err
			}
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM academy.alumni_profiles`).Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				t.Fatal("approval auto-published alumni")
			}
			return rollback
		})
		if !errors.Is(err, rollback) {
			t.Fatal(err)
		}
	})
	for _, status := range []academy.CapstoneStatus{academy.CapstoneStatusSubmitted, academy.CapstoneStatusChangesRequested} {
		t.Run(string(status), func(t *testing.T) {
			g := makeGraph()
			g.Graduation, g.Alumni = nil, nil
			g.Capstone.Status = status
			if status == academy.CapstoneStatusSubmitted {
				g.Capstone.Reviews = nil
				g.Capstone.ReviewedAt = nil
			} else {
				g.Capstone.Reviews[0].Decision = academy.CapstoneReviewChangesRequested
			}
			err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
				if err := importGraph(ctx, tx, g); err != nil {
					return err
				}
				var unchanged bool
				if err := tx.QueryRow(ctx, `SELECT status='active' FROM academy.enrollments WHERE id=$1::uuid`, active.ID).Scan(&unchanged); err != nil {
					return err
				}
				if !unchanged {
					t.Fatal("non-approved capstone graduated learner")
				}
				return rollback
			})
			if !errors.Is(err, rollback) {
				t.Fatal(err)
			}
		})
	}
	g := makeGraph()
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := importGraph(ctx, tx, g); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	assertNoImport()
	// Concurrent import attempts serialize on the enrollment. Exactly one may
	// complete it; the other must not adopt or overwrite the committed graph.
	results := make(chan error, 2)
	for range 2 {
		go func() {
			results <- pool.WithinTransaction(ctx, func(tx database.Transaction) error { return importGraph(ctx, tx, g) })
		}()
	}
	successes, conflicts := 0, 0
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if errors.Is(err, academy.ErrCapstoneConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent import: success=%d conflicts=%d", successes, conflicts)
	}
	store := academy.NewPostgreSQLCapstoneStore(pool)
	service, err := academy.NewCapstoneService(store, identityAcademyAuthorizer{service: auth}, &concurrentAcademyIDs{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the production public HTTP handlers over a real loopback server.
	// Only the capstone routes are configured; unrelated routes are not exercised.
	api := &httpapi.AcademyAPI{}
	if err := api.ConfigureCapstones(service); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mux)
	defer server.Close()
	getPublic := func(expected int) map[string]any {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/academy/alumni/"+g.Alumni.Slug, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != expected {
			t.Fatalf("public alumni HTTP status=%d expected=%d", response.StatusCode, expected)
		}
		var body struct {
			Data map[string]any `json:"data"`
		}
		if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		return body.Data
	}
	publicJSON := getPublic(http.StatusOK)
	if publicJSON["slug"] != g.Alumni.Slug || publicJSON["capstoneTitle"] != g.Capstone.Title {
		t.Fatalf("imported public HTTP snapshot: %+v", publicJSON)
	}
	for _, private := range []string{"userId", "enrollmentId", "graduationId", "reviews", "feedback", "email"} {
		if _, exists := publicJSON[private]; exists {
			t.Fatalf("public HTTP response leaked %s", private)
		}
	}
	public, err := service.PublicAlumniBySlug(ctx, g.Alumni.Slug)
	if err != nil || public.ID != g.Alumni.ID || public.Slug != "cohort-one-original-slug" || !public.CreatedAt.Equal(g.Alumni.CreatedAt) {
		t.Fatalf("public alumni journey: %+v %v", public, err)
	}
	history, err := service.Mine(ctx, active.UserID, active.ID)
	if err != nil || len(history.Revisions) != 1 || len(history.Reviews) != 1 || !history.Reviews[0].DecidedAt.Equal(g.Capstone.Reviews[0].DecidedAt) {
		t.Fatalf("learner history: %+v %v", history, err)
	}
	if _, err := service.Mine(ctx, academy.UserID(academyAdminUserID), active.ID); !errors.Is(err, academy.ErrCapstoneNotFound) {
		t.Fatalf("private learner history leaked: %v", err)
	}
	e, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).FindEnrollment(ctx, active.ID)
	if err != nil || e.Status != academy.EnrollmentStatusCompleted || e.CompletedAt == nil || !e.CompletedAt.Equal(g.Graduation.ApprovedAt) {
		t.Fatalf("historical completion: %+v %v", e, err)
	}
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error { return importGraph(ctx, tx, g) }); err == nil {
		t.Fatal("duplicate import adopted existing data")
	}
	// Operational unpublication must survive any attempted re-import.
	unpublished := public
	if err := unpublished.Unpublish(academy.UserID(academyAdminUserID), "Withdraw publication", public.UpdatedAt, public.UpdatedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UnpublishAlumni(ctx, unpublished, public.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	var eventsBeforeReplay int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM shared.outbox_events`).Scan(&eventsBeforeReplay); err != nil || eventsBeforeReplay != initialEvents+1 {
		t.Fatalf("import emitted historical events: before=%d after=%d %v", initialEvents, eventsBeforeReplay, err)
	}
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error { return importGraph(ctx, tx, g) }); err == nil {
		t.Fatal("re-import overwrote operational state")
	}
	if _, err := service.PublicAlumniBySlug(ctx, public.Slug); !errors.Is(err, academy.ErrAlumniProfileNotFound) {
		t.Fatalf("unpublished alumni exposed after replay: %v", err)
	}
	getPublic(http.StatusNotFound)
}

type legacyCapstoneReviewerLookup struct{ users *identity.UserRepository }

func (lookup legacyCapstoneReviewerLookup) LegacyCapstoneReviewerExists(ctx context.Context, id academy.UserID) (bool, error) {
	_, err := lookup.users.FindByID(ctx, identity.UserID(id))
	if errors.Is(err, identity.ErrUserNotFound) {
		return false, nil
	}
	return err == nil, err
}
