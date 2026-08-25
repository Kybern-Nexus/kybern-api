package integration_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/content"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestContentBlogLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	clock := &blogTestClock{now: time.Date(2026, 8, 25, 9, 0, 0, 0, time.UTC)}
	service, err := content.NewBlogService(content.NewPostgreSQLBlogStore(db), blogAllowAuthorizer{}, blogUUIDGenerator{}, clock)
	if err != nil {
		t.Fatalf("new blog service: %v", err)
	}
	actor := content.UserID("51000000-0000-4000-8000-000000000001")
	visitorA := blogVisitor(t, 0x11)
	visitorB := blogVisitor(t, 0x22)

	post, err := service.CreatePost(ctx, content.CreateBlogPostInput{ActorID: actor, Slug: "reliable-go-services", Title: "Reliable Go Services"})
	if err != nil || post.Status != content.BlogPostStatusDraft || post.Version != 1 {
		t.Fatalf("create post = %+v, %v", post, err)
	}
	if _, err := service.Metrics(ctx, post.Slug, nil); !errors.Is(err, content.ErrBlogPostNotFound) {
		t.Fatalf("draft metrics error = %v", err)
	}
	post, err = service.PublishPost(ctx, content.BlogPostMutationInput{ActorID: actor, PostID: post.ID, ExpectedVersion: post.Version})
	if err != nil || post.Status != content.BlogPostStatusPublished || post.Version != 2 {
		t.Fatalf("publish post = %+v, %v", post, err)
	}

	metrics, err := service.TrackView(ctx, post.Slug, visitorA)
	if err != nil || metrics.Views != 1 {
		t.Fatalf("first view = %+v, %v", metrics, err)
	}
	metrics, err = service.TrackView(ctx, post.Slug, visitorA)
	if err != nil || metrics.Views != 1 {
		t.Fatalf("duplicate daily view = %+v, %v", metrics, err)
	}
	clock.now = clock.now.Add(24 * time.Hour)
	metrics, err = service.TrackView(ctx, post.Slug, visitorA)
	if err != nil || metrics.Views != 2 {
		t.Fatalf("next-day view = %+v, %v", metrics, err)
	}
	metrics, err = service.SetPostLike(ctx, post.Slug, visitorA, true)
	if err != nil || metrics.Likes != 1 || !metrics.Liked {
		t.Fatalf("first post like = %+v, %v", metrics, err)
	}
	metrics, err = service.SetPostLike(ctx, post.Slug, visitorA, true)
	if err != nil || metrics.Likes != 1 {
		t.Fatalf("idempotent post like = %+v, %v", metrics, err)
	}
	metrics, err = service.SetPostLike(ctx, post.Slug, visitorA, false)
	if err != nil || metrics.Likes != 0 || metrics.Liked {
		t.Fatalf("post unlike = %+v, %v", metrics, err)
	}

	comment, err := service.SubmitComment(ctx, content.SubmitBlogCommentInput{Slug: post.Slug, DisplayName: "A Reader", Body: "This is a useful explanation.", VisitorDigest: &visitorA})
	if err != nil || comment.Status != content.BlogCommentStatusPending || comment.PublicRevisionID != nil {
		t.Fatalf("submit comment = %+v, %v", comment, err)
	}
	page, err := service.PublicComments(ctx, post.Slug, &visitorA, 20, 0)
	if err != nil || page.Total != 0 {
		t.Fatalf("pending public comments = %+v, %v", page, err)
	}
	comment, err = service.ModerateComment(ctx, content.ModerateBlogCommentInput{ActorID: actor, CommentID: comment.ID, ExpectedVersion: comment.Version, Decision: content.BlogModerationApprove})
	if err != nil || !comment.Public() || comment.Status != content.BlogCommentStatusApproved {
		t.Fatalf("approve comment = %+v, %v", comment, err)
	}
	approvedBody := comment.Body

	reply, err := service.SubmitComment(ctx, content.SubmitBlogCommentInput{Slug: post.Slug, ParentID: &comment.ID, DisplayName: "Another Reader", Body: "The retry example helped.", VisitorDigest: &visitorB})
	if err != nil || reply.Depth != 1 || reply.RootID != comment.ID {
		t.Fatalf("submit reply = %+v, %v", reply, err)
	}
	comment, err = service.EditComment(ctx, content.EditBlogCommentInput{CommentID: comment.ID, ExpectedVersion: comment.Version, Body: "This edited text must be reviewed.", VisitorDigest: &visitorA})
	if err != nil || comment.Status != content.BlogCommentStatusPending || comment.Body == approvedBody {
		t.Fatalf("edit approved comment = %+v, %v", comment, err)
	}
	page, err = service.PublicComments(ctx, post.Slug, &visitorA, 20, 0)
	if err != nil || page.Total != 1 || page.Items[0].Body != approvedBody {
		t.Fatalf("public revision while edit pending = %+v, %v", page, err)
	}
	comment, err = service.ModerateComment(ctx, content.ModerateBlogCommentInput{ActorID: actor, CommentID: comment.ID, ExpectedVersion: comment.Version, Decision: content.BlogModerationApprove})
	if err != nil || comment.Body != "This edited text must be reviewed." {
		t.Fatalf("approve edit = %+v, %v", comment, err)
	}
	comment, err = service.SetCommentLike(ctx, comment.ID, visitorB, true)
	if err != nil || comment.Likes != 1 || !comment.Liked {
		t.Fatalf("first comment like = %+v, %v", comment, err)
	}
	comment, err = service.SetCommentLike(ctx, comment.ID, visitorB, true)
	if err != nil || comment.Likes != 1 {
		t.Fatalf("idempotent comment like = %+v, %v", comment, err)
	}
	comment, err = service.ModerateComment(ctx, content.ModerateBlogCommentInput{ActorID: actor, CommentID: comment.ID, ExpectedVersion: comment.Version, Decision: content.BlogModerationHide, Reason: "Temporarily hidden for policy review."})
	if err != nil || comment.HiddenAt == nil {
		t.Fatalf("hide comment = %+v, %v", comment, err)
	}
	page, err = service.PublicComments(ctx, post.Slug, nil, 20, 0)
	if err != nil || page.Total != 0 {
		t.Fatalf("hidden public comments = %+v, %v", page, err)
	}
	comment, err = service.ModerateComment(ctx, content.ModerateBlogCommentInput{ActorID: actor, CommentID: comment.ID, ExpectedVersion: comment.Version, Decision: content.BlogModerationRestore})
	if err != nil || comment.HiddenAt != nil {
		t.Fatalf("restore comment = %+v, %v", comment, err)
	}

	stats, err := service.Stats(ctx, actor, 20, 0)
	if err != nil || stats.Total != 1 || len(stats.Items) != 1 || stats.Items[0].Views != 2 || stats.Items[0].PublicComments != 1 || stats.Items[0].PendingComments != 1 {
		t.Fatalf("blog stats = %+v, %v", stats, err)
	}
	var createdEvents, moderatedEvents int
	var payloads string
	if err := db.QueryRow(ctx, `SELECT
		COUNT(*) FILTER (WHERE event_type='content.comment.created.v1'),
		COUNT(*) FILTER (WHERE event_type='content.comment.moderated.v1'),
		COALESCE(string_agg(payload::text,' '),'')
		FROM shared.outbox_events WHERE event_type LIKE 'content.comment.%'`).Scan(&createdEvents, &moderatedEvents, &payloads); err != nil {
		t.Fatalf("read blog outbox: %v", err)
	}
	if createdEvents != 2 || moderatedEvents != 4 || strings.Contains(payloads, "useful explanation") || strings.Contains(payloads, "A Reader") {
		t.Fatalf("outbox counts=%d/%d payloads=%s", createdEvents, moderatedEvents, payloads)
	}
	if _, err := db.Exec(ctx, `UPDATE content.blog_comment_revisions SET body='mutated' WHERE comment_id=$1::uuid`, comment.ID); !blogConstraint(err) {
		t.Fatalf("revision mutation error = %v", err)
	}
	if _, err := db.Exec(ctx, `DELETE FROM content.blog_posts WHERE id=$1::uuid`, post.ID); !blogConstraint(err) {
		t.Fatalf("post deletion error = %v", err)
	}
}

func blogVisitor(t *testing.T, value byte) content.VisitorDigest {
	t.Helper()
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = value
	}
	digest, err := content.ParseVisitorToken(base64.RawURLEncoding.EncodeToString(raw))
	if err != nil {
		t.Fatalf("parse visitor: %v", err)
	}
	return digest
}

type blogAllowAuthorizer struct{}

func (blogAllowAuthorizer) HasPermission(context.Context, content.UserID, string) (bool, error) {
	return true, nil
}

type blogUUIDGenerator struct{}

func (blogUUIDGenerator) NewID() string { return uuid.NewString() }

type blogTestClock struct{ now time.Time }

func (clock *blogTestClock) Now() time.Time { return clock.now }

func blogConstraint(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23514")
}
