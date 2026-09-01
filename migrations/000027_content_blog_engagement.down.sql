BEGIN;

DROP TRIGGER IF EXISTS content_blog_moderation_immutable ON content.blog_comment_moderation_decisions;
DROP TRIGGER IF EXISTS content_blog_revisions_immutable ON content.blog_comment_revisions;
DROP FUNCTION IF EXISTS content.prevent_blog_history_mutation();
DROP TABLE IF EXISTS content.blog_comment_likes;
DROP TABLE IF EXISTS content.blog_comment_moderation_decisions;
ALTER TABLE IF EXISTS content.blog_comments
    DROP CONSTRAINT IF EXISTS blog_comments_public_revision_fk,
    DROP CONSTRAINT IF EXISTS blog_comments_current_revision_fk;
DROP TABLE IF EXISTS content.blog_comment_revisions;
DROP TABLE IF EXISTS content.blog_comments;
DROP TABLE IF EXISTS content.blog_post_likes;
DROP TABLE IF EXISTS content.blog_post_viewers;
DROP TABLE IF EXISTS content.blog_post_metrics;
DROP TABLE IF EXISTS content.blog_posts;

DELETE FROM auth.permissions WHERE permission_key = 'content.comment.moderate';

COMMIT;
