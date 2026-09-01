BEGIN;

INSERT INTO auth.permissions (id, permission_key, name, description, created_at, updated_at)
VALUES (
    '00000000-0000-4000-8000-000000000027'::uuid,
    'content.comment.moderate',
    'Moderate blog comments',
    'Reviews, hides, and restores public blog comments.',
    TIMESTAMPTZ '2026-08-25 00:00:00+00',
    TIMESTAMPTZ '2026-08-25 00:00:00+00'
);

CREATE TABLE content.blog_posts (
    id UUID PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'draft',
    created_by_user_id UUID NOT NULL,
    updated_by_user_id UUID NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    published_at TIMESTAMPTZ,
    unpublished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT blog_posts_slug_check CHECK (
        slug ~ '^[a-z0-9]+(?:-[a-z0-9]+)*$' AND CHAR_LENGTH(slug) BETWEEN 2 AND 180
    ),
    CONSTRAINT blog_posts_title_check CHECK (
        title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 240
    ),
    CONSTRAINT blog_posts_status_check CHECK (status IN ('draft', 'published', 'unpublished')),
    CONSTRAINT blog_posts_version_check CHECK (version > 0),
    CONSTRAINT blog_posts_timeline_check CHECK (
        updated_at >= created_at
        AND (published_at IS NULL OR published_at BETWEEN created_at AND updated_at)
        AND (unpublished_at IS NULL OR unpublished_at BETWEEN created_at AND updated_at)
        AND (
            (status = 'draft' AND published_at IS NULL AND unpublished_at IS NULL)
            OR (status = 'published' AND published_at IS NOT NULL AND unpublished_at IS NULL)
            OR (status = 'unpublished' AND published_at IS NOT NULL AND unpublished_at IS NOT NULL AND unpublished_at >= published_at)
        )
    )
);

CREATE TABLE content.blog_post_metrics (
    post_id UUID PRIMARY KEY REFERENCES content.blog_posts (id) ON DELETE RESTRICT,
    views BIGINT NOT NULL DEFAULT 0,
    likes BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT blog_post_metrics_counts_check CHECK (views >= 0 AND likes >= 0)
);

CREATE TABLE content.blog_post_viewers (
    post_id UUID NOT NULL REFERENCES content.blog_posts (id) ON DELETE RESTRICT,
    visitor_digest BYTEA NOT NULL,
    last_counted_on DATE NOT NULL,
    first_seen_at TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (post_id, visitor_digest),
    CONSTRAINT blog_post_viewers_digest_check CHECK (OCTET_LENGTH(visitor_digest) = 32),
    CONSTRAINT blog_post_viewers_timeline_check CHECK (last_seen_at >= first_seen_at)
);

CREATE TABLE content.blog_post_likes (
    post_id UUID NOT NULL REFERENCES content.blog_posts (id) ON DELETE RESTRICT,
    visitor_digest BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (post_id, visitor_digest),
    CONSTRAINT blog_post_likes_digest_check CHECK (OCTET_LENGTH(visitor_digest) = 32)
);

CREATE TABLE content.blog_comments (
    id UUID PRIMARY KEY,
    post_id UUID NOT NULL REFERENCES content.blog_posts (id) ON DELETE RESTRICT,
    parent_id UUID,
    root_id UUID NOT NULL,
    depth SMALLINT NOT NULL,
    author_user_id UUID,
    author_visitor_digest BYTEA,
    display_name TEXT NOT NULL,
    current_revision_id UUID NOT NULL,
    public_revision_id UUID,
    moderation_status TEXT NOT NULL DEFAULT 'pending',
    hidden_at TIMESTAMPTZ,
    hidden_by_user_id UUID,
    version BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT blog_comments_post_id_key UNIQUE (post_id, id),
    CONSTRAINT blog_comments_author_check CHECK (
        (author_user_id IS NULL) <> (author_visitor_digest IS NULL)
        AND (author_visitor_digest IS NULL OR OCTET_LENGTH(author_visitor_digest) = 32)
    ),
    CONSTRAINT blog_comments_display_name_check CHECK (
        display_name = BTRIM(display_name) AND CHAR_LENGTH(display_name) BETWEEN 1 AND 100
    ),
    CONSTRAINT blog_comments_thread_check CHECK (
        depth BETWEEN 0 AND 3
        AND ((depth = 0 AND parent_id IS NULL AND root_id = id) OR (depth > 0 AND parent_id IS NOT NULL))
    ),
    CONSTRAINT blog_comments_moderation_status_check CHECK (
        moderation_status IN ('pending', 'approved', 'rejected')
    ),
    CONSTRAINT blog_comments_visibility_check CHECK (
        (public_revision_id IS NULL OR moderation_status IN ('approved', 'pending', 'rejected'))
        AND ((hidden_at IS NULL AND hidden_by_user_id IS NULL) OR (hidden_at IS NOT NULL AND hidden_by_user_id IS NOT NULL))
    ),
    CONSTRAINT blog_comments_version_check CHECK (version > 0),
    CONSTRAINT blog_comments_timeline_check CHECK (updated_at >= created_at),
    CONSTRAINT blog_comments_parent_fk FOREIGN KEY (post_id, parent_id)
        REFERENCES content.blog_comments (post_id, id) DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT blog_comments_root_fk FOREIGN KEY (post_id, root_id)
        REFERENCES content.blog_comments (post_id, id) DEFERRABLE INITIALLY DEFERRED
);

CREATE TABLE content.blog_comment_revisions (
    id UUID PRIMARY KEY,
    comment_id UUID NOT NULL REFERENCES content.blog_comments (id) ON DELETE RESTRICT,
    revision_number INTEGER NOT NULL,
    body TEXT NOT NULL,
    editor_user_id UUID,
    editor_visitor_digest BYTEA,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT blog_comment_revisions_comment_id_key UNIQUE (comment_id, id),
    CONSTRAINT blog_comment_revisions_number_key UNIQUE (comment_id, revision_number),
    CONSTRAINT blog_comment_revisions_number_check CHECK (revision_number > 0),
    CONSTRAINT blog_comment_revisions_body_check CHECK (
        body = BTRIM(body) AND CHAR_LENGTH(body) BETWEEN 1 AND 5000
    ),
    CONSTRAINT blog_comment_revisions_editor_check CHECK (
        (editor_user_id IS NULL) <> (editor_visitor_digest IS NULL)
        AND (editor_visitor_digest IS NULL OR OCTET_LENGTH(editor_visitor_digest) = 32)
    )
);

ALTER TABLE content.blog_comments
    ADD CONSTRAINT blog_comments_current_revision_fk
        FOREIGN KEY (id, current_revision_id)
        REFERENCES content.blog_comment_revisions (comment_id, id)
        DEFERRABLE INITIALLY DEFERRED,
    ADD CONSTRAINT blog_comments_public_revision_fk
        FOREIGN KEY (id, public_revision_id)
        REFERENCES content.blog_comment_revisions (comment_id, id)
        DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE content.blog_comment_moderation_decisions (
    id UUID PRIMARY KEY,
    comment_id UUID NOT NULL REFERENCES content.blog_comments (id) ON DELETE RESTRICT,
    revision_id UUID NOT NULL,
    decision TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    decided_by_user_id UUID NOT NULL,
    decided_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT blog_comment_moderation_revision_fk FOREIGN KEY (comment_id, revision_id)
        REFERENCES content.blog_comment_revisions (comment_id, id) ON DELETE RESTRICT,
    CONSTRAINT blog_comment_moderation_decision_check CHECK (
        decision IN ('approve', 'reject', 'hide', 'restore')
        AND reason = BTRIM(reason) AND CHAR_LENGTH(reason) <= 1000
        AND (decision NOT IN ('reject', 'hide') OR CHAR_LENGTH(reason) > 0)
    )
);

CREATE TABLE content.blog_comment_likes (
    comment_id UUID NOT NULL REFERENCES content.blog_comments (id) ON DELETE RESTRICT,
    visitor_digest BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (comment_id, visitor_digest),
    CONSTRAINT blog_comment_likes_digest_check CHECK (OCTET_LENGTH(visitor_digest) = 32)
);

CREATE INDEX idx_content_blog_posts_public
    ON content.blog_posts (published_at DESC, id) WHERE status = 'published';
CREATE INDEX idx_content_blog_comments_public
    ON content.blog_comments (post_id, created_at, id)
    WHERE public_revision_id IS NOT NULL AND hidden_at IS NULL;
CREATE INDEX idx_content_blog_comments_moderation
    ON content.blog_comments (moderation_status, updated_at, id);
CREATE INDEX idx_content_blog_comment_revisions_comment
    ON content.blog_comment_revisions (comment_id, revision_number DESC);
CREATE INDEX idx_content_blog_moderation_history
    ON content.blog_comment_moderation_decisions (comment_id, decided_at, id);

CREATE FUNCTION content.prevent_blog_history_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'blog revision and moderation history is immutable'
        USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER content_blog_revisions_immutable
BEFORE UPDATE OR DELETE ON content.blog_comment_revisions
FOR EACH ROW EXECUTE FUNCTION content.prevent_blog_history_mutation();

CREATE TRIGGER content_blog_moderation_immutable
BEFORE UPDATE OR DELETE ON content.blog_comment_moderation_decisions
FOR EACH ROW EXECUTE FUNCTION content.prevent_blog_history_mutation();

COMMIT;
