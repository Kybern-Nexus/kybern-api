package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	discussionLearnerOne identity.UserID        = "c1000000-0000-4000-8000-000000000001"
	discussionLearnerTwo identity.UserID        = "c2000000-0000-4000-8000-000000000002"
	discussionPaymentOne academy.BillingEventID = "c3000000-0000-4000-8000-000000000003"
	discussionPaymentTwo academy.BillingEventID = "c4000000-0000-4000-8000-000000000004"
)

func TestAcademyDiscussionsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, discussionLearnerOne, "discussion-one@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, discussionLearnerTwo, "discussion-two@example.com", base.Add(2*time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)

	applications, err := academy.NewApplicationEnrollmentService(academy.NewPostgreSQLApplicationEnrollmentStore(pool), postgresWorkflowIdentity{users: users, authorization: authorization}, &concurrentAcademyIDs{}, &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)})
	if err != nil {
		t.Fatalf("construct application service: %v", err)
	}
	createDiscussionEnrollment(t, ctx, pool, applications, discussionLearnerOne, discussionPaymentOne, cohort, course, cohort.ApplicationsOpenAt.Add(3*time.Minute))
	activeTwo := createDiscussionEnrollment(t, ctx, pool, applications, discussionLearnerTwo, discussionPaymentTwo, cohort, course, cohort.ApplicationsOpenAt.Add(5*time.Minute))

	clock := &mutableAcademyClock{now: activeTwo.UpdatedAt.Add(time.Minute)}
	service, err := academy.NewDiscussionService(academy.NewPostgreSQLDiscussionStore(pool), identityAcademyAuthorizer{service: authorization}, &concurrentAcademyIDs{}, clock)
	if err != nil {
		t.Fatalf("construct discussion service: %v", err)
	}
	if _, err := service.ListThreads(ctx, academy.UserID(academyDeniedUserID), course.ID, "", "", 20, 0); !errors.Is(err, academy.ErrDiscussionForbidden) {
		t.Fatalf("non-participant list error = %v", err)
	}

	thread, err := service.CreateThread(ctx, academy.CreateDiscussionThreadInput{
		ActorID: academy.UserID(discussionLearnerOne), CourseID: course.ID,
		Draft: academy.DiscussionThreadDraft{
			Title: "Why does the deployment remain unavailable?", Content: "The rollout completed, but readiness never becomes healthy.", Category: academy.DiscussionCategoryDebugging,
			Media:          []academy.DiscussionMediaInput{{ObjectKey: "discussions/" + string(discussionLearnerOne) + "/opaque-object-1", Filename: "readiness.log", ContentType: "text/plain", SizeBytes: 128, SHA256: strings.Repeat("a", 64)}},
			MentionUserIDs: []academy.UserID{academy.UserID(discussionLearnerTwo)},
		},
	})
	if err != nil || thread.RevisionCount != 1 || len(thread.CurrentRevision.Media) != 1 || len(thread.CurrentRevision.Mentions) != 1 {
		t.Fatalf("created discussion thread = %+v, %v", thread, err)
	}
	if thread.CurrentRevision.Media[0].ObjectKey == "" {
		t.Fatal("repository must retain the private media object key")
	}
	page, err := service.ListThreads(ctx, academy.UserID(discussionLearnerTwo), course.ID, academy.DiscussionCategoryDebugging, "readiness", 20, 0)
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("discussion search page = %+v, %v", page, err)
	}

	clock.Advance(time.Minute)
	reaction, changed, err := service.SetReaction(ctx, academy.DiscussionReactionInput{ActorID: academy.UserID(discussionLearnerTwo), EntityType: academy.DiscussionEntityThread, EntityID: string(thread.ID), ReactionType: academy.DiscussionReactionHelpful})
	if err != nil || !changed || !reaction.Active {
		t.Fatalf("set discussion reaction = %+v changed=%t, %v", reaction, changed, err)
	}
	if _, changed, err = service.SetReaction(ctx, academy.DiscussionReactionInput{ActorID: academy.UserID(discussionLearnerTwo), EntityType: academy.DiscussionEntityThread, EntityID: string(thread.ID), ReactionType: academy.DiscussionReactionHelpful}); err != nil || changed {
		t.Fatalf("idempotent reaction set changed=%t, %v", changed, err)
	}
	clock.Advance(time.Minute)
	if _, changed, err = service.RemoveReaction(ctx, academy.DiscussionReactionInput{ActorID: academy.UserID(discussionLearnerTwo), EntityType: academy.DiscussionEntityThread, EntityID: string(thread.ID), ReactionType: academy.DiscussionReactionHelpful}); err != nil || !changed {
		t.Fatalf("remove reaction changed=%t, %v", changed, err)
	}
	if _, changed, err = service.RemoveReaction(ctx, academy.DiscussionReactionInput{ActorID: academy.UserID(discussionLearnerTwo), EntityType: academy.DiscussionEntityThread, EntityID: string(thread.ID), ReactionType: academy.DiscussionReactionHelpful}); err != nil || changed {
		t.Fatalf("idempotent reaction removal changed=%t, %v", changed, err)
	}

	clock.Advance(time.Minute)
	reply, err := service.CreateReply(ctx, academy.CreateDiscussionReplyInput{ActorID: academy.UserID(discussionLearnerTwo), ThreadID: thread.ID, Draft: academy.DiscussionReplyDraft{Content: "Inspect the readiness probe path and container port.", MentionUserIDs: []academy.UserID{academy.UserID(discussionLearnerOne)}}})
	if err != nil || reply.RevisionCount != 1 {
		t.Fatalf("created discussion reply = %+v, %v", reply, err)
	}
	clock.Advance(time.Minute)
	editedReply, err := service.UpdateReply(ctx, academy.UpdateDiscussionReplyInput{ActorID: academy.UserID(discussionLearnerTwo), ReplyID: reply.ID, ExpectedUpdatedAt: reply.UpdatedAt, Draft: academy.DiscussionReplyDraft{Content: "Inspect the readiness probe path, scheme, and container port."}})
	if err != nil || editedReply.RevisionCount != 2 {
		t.Fatalf("edited discussion reply = %+v, %v", editedReply, err)
	}
	if _, err := service.UpdateReply(ctx, academy.UpdateDiscussionReplyInput{ActorID: academy.UserID(discussionLearnerTwo), ReplyID: reply.ID, ExpectedUpdatedAt: reply.UpdatedAt, Draft: academy.DiscussionReplyDraft{Content: "Stale edit must fail."}}); !errors.Is(err, academy.ErrDiscussionConflict) {
		t.Fatalf("stale reply update error = %v", err)
	}

	clock.Advance(time.Minute)
	endorsement, err := service.EndorseReply(ctx, academy.EndorseDiscussionReplyInput{ActorID: academy.UserID(academyLeadUserID), ReplyID: reply.ID})
	if err != nil || endorsement.ReplyID != reply.ID {
		t.Fatalf("discussion endorsement = %+v, %v", endorsement, err)
	}
	if _, err := service.EndorseReply(ctx, academy.EndorseDiscussionReplyInput{ActorID: academy.UserID(academyLeadUserID), ReplyID: reply.ID}); !errors.Is(err, academy.ErrDiscussionConflict) {
		t.Fatalf("duplicate endorsement error = %v", err)
	}

	detail, total, err := service.GetThread(ctx, academy.UserID(discussionLearnerOne), thread.ID, 20, 0)
	if err != nil || total != 1 || len(detail.Replies) != 1 || detail.Replies[0].Endorsement == nil || detail.Thread.ReplyCount != 1 {
		t.Fatalf("discussion detail = %+v total=%d, %v", detail, total, err)
	}
	clock.Advance(time.Minute)
	editedThread, err := service.UpdateThread(ctx, academy.UpdateDiscussionThreadInput{ActorID: academy.UserID(discussionLearnerOne), ThreadID: thread.ID, ExpectedUpdatedAt: detail.Thread.UpdatedAt, Draft: academy.DiscussionThreadDraft{Title: "Why did the deployment remain unavailable?", Content: "The readiness probe targeted the wrong container port.", Category: academy.DiscussionCategoryLearning}})
	if err != nil || editedThread.RevisionCount != 2 {
		t.Fatalf("edited discussion thread = %+v, %v", editedThread, err)
	}

	completedAt := clock.now.Add(time.Minute)
	if _, err := pool.Exec(ctx, `UPDATE academy.enrollments SET status='completed',status_changed_at=$2,completed_at=$2,updated_at=$2 WHERE id=$1::uuid`, activeTwo.ID, completedAt); err != nil {
		t.Fatalf("complete discussion learner: %v", err)
	}
	clock.now = completedAt.Add(time.Minute)
	if _, _, err := service.GetThread(ctx, academy.UserID(discussionLearnerTwo), thread.ID, 20, 0); err != nil {
		t.Fatalf("completed learner read: %v", err)
	}
	if _, err := service.CreateReply(ctx, academy.CreateDiscussionReplyInput{ActorID: academy.UserID(discussionLearnerTwo), ThreadID: thread.ID, Draft: academy.DiscussionReplyDraft{Content: "Completed learners are read-only."}}); !errors.Is(err, academy.ErrDiscussionForbidden) {
		t.Fatalf("completed learner write error = %v", err)
	}

	clock.Advance(time.Minute)
	resolved, err := service.ResolveThread(ctx, academy.DiscussionThreadMutationInput{ActorID: academy.UserID(academyLeadUserID), ThreadID: thread.ID, ExpectedUpdatedAt: editedThread.UpdatedAt})
	if err != nil || resolved.Status != academy.DiscussionStatusResolved {
		t.Fatalf("resolved discussion thread = %+v, %v", resolved, err)
	}
	if _, err := service.CreateReply(ctx, academy.CreateDiscussionReplyInput{ActorID: academy.UserID(discussionLearnerOne), ThreadID: thread.ID, Draft: academy.DiscussionReplyDraft{Content: "Resolved threads reject new replies."}}); !errors.Is(err, academy.ErrDiscussionConflict) {
		t.Fatalf("reply to resolved thread error = %v", err)
	}
	clock.Advance(time.Minute)
	removed, err := service.RemoveThread(ctx, academy.DiscussionThreadMutationInput{ActorID: academy.UserID(academyAdminUserID), ThreadID: thread.ID, ExpectedUpdatedAt: resolved.UpdatedAt, Reason: "Retained as an immutable moderation record."})
	if err != nil || removed.Status != academy.DiscussionStatusRemoved {
		t.Fatalf("removed discussion thread = %+v, %v", removed, err)
	}

	assertDiscussionDatabaseInvariants(t, ctx, pool, thread.ID, reply.ID)
	assertDiscussionEventPrivacy(t, ctx, pool, thread.ID)
}

func createDiscussionEnrollment(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, service *academy.ApplicationEnrollmentService, learner identity.UserID, event academy.BillingEventID, cohort academy.Cohort, course academy.Course, activatedAt time.Time) academy.Enrollment {
	t.Helper()
	application, err := service.SubmitApplication(ctx, workflowSubmissionInput(learner, cohort.ID, course.ID))
	if err != nil {
		t.Fatalf("submit discussion application for %s: %v", learner, err)
	}
	_, pending, err := service.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{ApplicationID: application.Application.ID, BillingEventID: event, PayerUserID: academy.UserID(learner), PaidAt: activatedAt.Add(-time.Minute)})
	if err != nil {
		t.Fatalf("confirm discussion payment for %s: %v", learner, err)
	}
	return activateEnrollmentFixture(t, ctx, pool, pending, activatedAt)
}

func assertDiscussionDatabaseInvariants(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, thread academy.DiscussionThreadID, reply academy.DiscussionReplyID) {
	t.Helper()
	var threadRevisions, replyRevisions, media, mentions, endorsements int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.discussion_thread_revisions WHERE thread_id=$1::uuid`, thread).Scan(&threadRevisions); err != nil || threadRevisions != 2 {
		t.Fatalf("thread revisions = %d, %v", threadRevisions, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.discussion_reply_revisions WHERE reply_id=$1::uuid`, reply).Scan(&replyRevisions); err != nil || replyRevisions != 2 {
		t.Fatalf("reply revisions = %d, %v", replyRevisions, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.discussion_media`).Scan(&media); err != nil || media != 1 {
		t.Fatalf("discussion media = %d, %v", media, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.discussion_mentions`).Scan(&mentions); err != nil || mentions != 2 {
		t.Fatalf("discussion mentions = %d, %v", mentions, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.discussion_reply_endorsements WHERE reply_id=$1::uuid`, reply).Scan(&endorsements); err != nil || endorsements != 1 {
		t.Fatalf("discussion endorsements = %d, %v", endorsements, err)
	}
	var revision string
	if err := pool.QueryRow(ctx, `SELECT current_revision_id::text FROM academy.discussion_threads WHERE id=$1::uuid`, thread).Scan(&revision); err != nil {
		t.Fatalf("read discussion current revision: %v", err)
	}
	_, err := pool.Exec(ctx, `INSERT INTO academy.discussion_media (id,thread_revision_id,position,owner_user_id,object_key,filename,content_type,size_bytes,sha256,created_at) VALUES ('c5000000-0000-4000-8000-000000000005',$1::uuid,1,$2::uuid,$3,'spoof.txt','text/plain',1,$4,NOW())`, revision, discussionLearnerTwo, "discussions/"+string(discussionLearnerTwo)+"/spoof", strings.Repeat("b", 64))
	assertDatabaseConstraint(t, err, "media owned by someone other than the revision author")
	_, err = pool.Exec(ctx, `INSERT INTO academy.discussion_mentions (id,thread_revision_id,target_user_id,mentioned_by_user_id,created_at) VALUES ('c6000000-0000-4000-8000-000000000006',$1::uuid,$2::uuid,$3::uuid,NOW())`, revision, discussionLearnerOne, discussionLearnerTwo)
	assertDatabaseConstraint(t, err, "mention attributed to someone other than the revision author")
	_, err = pool.Exec(ctx, `UPDATE academy.discussion_thread_revisions SET content='changed' WHERE thread_id=$1::uuid`, thread)
	assertDatabaseConstraint(t, err, "mutable discussion thread revision")
	_, err = pool.Exec(ctx, `DELETE FROM academy.discussion_reply_endorsements WHERE reply_id=$1::uuid`, reply)
	assertDatabaseConstraint(t, err, "deleted discussion endorsement")
	_, err = pool.Exec(ctx, `DELETE FROM academy.discussion_threads WHERE id=$1::uuid`, thread)
	assertDatabaseConstraint(t, err, "deleted discussion thread")
}

func assertDiscussionEventPrivacy(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, thread academy.DiscussionThreadID) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT payload FROM shared.outbox_events WHERE payload->>'discussionThreadId'=$1 ORDER BY occurred_at,id`, thread)
	if err != nil {
		t.Fatalf("query discussion events: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			t.Fatalf("scan discussion event: %v", err)
		}
		encoded := string(payload)
		if strings.Contains(encoded, "readiness") || strings.Contains(encoded, "opaque-object") || strings.Contains(encoded, "probe") {
			t.Errorf("discussion event leaks content or media storage details: %s", encoded)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil || decoded["discussionThreadId"] != string(thread) {
			t.Errorf("discussion event payload = %#v, %v", decoded, err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate discussion events: %v", err)
	}
	if count != 9 {
		t.Fatalf("discussion event count = %d, want 9", count)
	}
}
