package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertContentBlogStorage(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var posts, metrics, viewers, postLikes, comments, revisions, decisions, commentLikes bool
	var publicIndex, moderationIndex, immutableFunction, revisionsTrigger, decisionsTrigger, permission, permissionUnassigned bool
	if err := database.QueryRow(ctx, `SELECT
        to_regclass('content.blog_posts') IS NOT NULL,
        to_regclass('content.blog_post_metrics') IS NOT NULL,
        to_regclass('content.blog_post_viewers') IS NOT NULL,
        to_regclass('content.blog_post_likes') IS NOT NULL,
        to_regclass('content.blog_comments') IS NOT NULL,
        to_regclass('content.blog_comment_revisions') IS NOT NULL,
        to_regclass('content.blog_comment_moderation_decisions') IS NOT NULL,
        to_regclass('content.blog_comment_likes') IS NOT NULL,
        to_regclass('content.idx_content_blog_comments_public') IS NOT NULL,
        to_regclass('content.idx_content_blog_comments_moderation') IS NOT NULL,
        to_regprocedure('content.prevent_blog_history_mutation()') IS NOT NULL,
        EXISTS (SELECT 1 FROM pg_trigger WHERE tgname='content_blog_revisions_immutable' AND NOT tgisinternal),
        EXISTS (SELECT 1 FROM pg_trigger WHERE tgname='content_blog_moderation_immutable' AND NOT tgisinternal),
        EXISTS (SELECT 1 FROM auth.permissions WHERE permission_key='content.comment.moderate'),
        NOT EXISTS (
            SELECT 1 FROM auth.role_permissions rp
            JOIN auth.permissions p ON p.id=rp.permission_id
            WHERE p.permission_key='content.comment.moderate'
        )`,
	).Scan(&posts, &metrics, &viewers, &postLikes, &comments, &revisions, &decisions, &commentLikes,
		&publicIndex, &moderationIndex, &immutableFunction, &revisionsTrigger, &decisionsTrigger, &permission, &permissionUnassigned); err != nil {
		t.Fatalf("query Content blog storage: %v", err)
	}
	values := []bool{posts, metrics, viewers, postLikes, comments, revisions, decisions, commentLikes,
		publicIndex, moderationIndex, immutableFunction, revisionsTrigger, decisionsTrigger, permission}
	for index, value := range values {
		if value != want {
			t.Fatalf("Content blog storage item %d exists = %t, want %t", index, value, want)
		}
	}
	if want && !permissionUnassigned {
		t.Fatal("content.comment.moderate migration permission was granted to a role")
	}
	if want {
		assertContentDoesNotReferenceAuth(t, ctx, database)
	}
}
