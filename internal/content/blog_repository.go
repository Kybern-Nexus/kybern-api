package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	commentCreatedEventType   = "content.comment.created.v1"
	commentModeratedEventType = "content.comment.moderated.v1"
)

const blogPostProjection = `id::text,slug,title,status,created_by_user_id::text,updated_by_user_id::text,version,published_at,unpublished_at,created_at,updated_at`
const qualifiedBlogPostProjection = `p.id::text,p.slug,p.title,p.status,p.created_by_user_id::text,p.updated_by_user_id::text,p.version,p.published_at,p.unpublished_at,p.created_at,p.updated_at`

type PostgreSQLBlogStore struct{ db Database }

func NewPostgreSQLBlogStore(db Database) *PostgreSQLBlogStore { return &PostgreSQLBlogStore{db: db} }

func (store *PostgreSQLBlogStore) BlogPost(ctx context.Context, id BlogPostID) (BlogPost, error) {
	return store.blogPostRow(ctx, `SELECT `+blogPostProjection+` FROM content.blog_posts WHERE id=$1::uuid`, id)
}

func (store *PostgreSQLBlogStore) BlogPostBySlug(ctx context.Context, slug string, publishedOnly bool) (BlogPost, error) {
	query := `SELECT ` + blogPostProjection + ` FROM content.blog_posts WHERE slug=$1`
	if publishedOnly {
		query += ` AND status='published'`
	}
	return store.blogPostRow(ctx, query, slug)
}

func (store *PostgreSQLBlogStore) blogPostRow(ctx context.Context, query string, argument any) (BlogPost, error) {
	value, err := scanBlogPost(store.db.QueryRow(ctx, query, argument))
	if errors.Is(err, pgx.ErrNoRows) {
		return BlogPost{}, ErrBlogPostNotFound
	}
	if err != nil {
		return BlogPost{}, fmt.Errorf("read Content blog post: %w", err)
	}
	return value, nil
}

func (store *PostgreSQLBlogStore) CreateBlogPost(ctx context.Context, value BlogPost) (BlogPost, error) {
	var stored BlogPost
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		stored, err = scanBlogPost(tx.QueryRow(ctx, `INSERT INTO content.blog_posts (
            id,slug,title,status,created_by_user_id,updated_by_user_id,version,
            published_at,unpublished_at,created_at,updated_at
        ) VALUES ($1::uuid,$2,$3,$4,$5::uuid,$6::uuid,$7,$8,$9,$10,$11)
        RETURNING `+blogPostProjection,
			value.ID, value.Slug, value.Title, value.Status, value.CreatedBy, value.UpdatedBy, value.Version,
			value.PublishedAt, value.UnpublishedAt, value.CreatedAt, value.UpdatedAt))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO content.blog_post_metrics (post_id,views,likes,updated_at) VALUES ($1::uuid,0,0,$2)`, value.ID, value.CreatedAt)
		return err
	})
	return stored, mapBlogWriteError("create Content blog post", err)
}

func (store *PostgreSQLBlogStore) UpdateBlogPost(ctx context.Context, value BlogPost, expectedVersion int64) (BlogPost, error) {
	stored, err := scanBlogPost(store.db.QueryRow(ctx, `UPDATE content.blog_posts SET slug=$1,title=$2,updated_by_user_id=$3::uuid,version=$4,updated_at=$5 WHERE id=$6::uuid AND version=$7 AND status<>'published' RETURNING `+blogPostProjection,
		value.Slug, value.Title, value.UpdatedBy, value.Version, value.UpdatedAt, value.ID, expectedVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return BlogPost{}, ErrConcurrentUpdate
	}
	return stored, mapBlogWriteError("update Content blog post", err)
}

func (store *PostgreSQLBlogStore) PublishBlogPost(ctx context.Context, value BlogPost, expectedVersion int64) (BlogPost, error) {
	stored, err := scanBlogPost(store.db.QueryRow(ctx, `UPDATE content.blog_posts SET status='published',updated_by_user_id=$1::uuid,version=$2,published_at=$3,unpublished_at=NULL,updated_at=$3 WHERE id=$4::uuid AND version=$5 AND status<>'published' RETURNING `+blogPostProjection,
		value.UpdatedBy, value.Version, value.UpdatedAt, value.ID, expectedVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return BlogPost{}, ErrConcurrentUpdate
	}
	return stored, mapBlogWriteError("publish Content blog post", err)
}

func (store *PostgreSQLBlogStore) UnpublishBlogPost(ctx context.Context, value BlogPost, expectedVersion int64) (BlogPost, error) {
	stored, err := scanBlogPost(store.db.QueryRow(ctx, `UPDATE content.blog_posts SET status='unpublished',updated_by_user_id=$1::uuid,version=$2,unpublished_at=$3,updated_at=$3 WHERE id=$4::uuid AND version=$5 AND status='published' RETURNING `+blogPostProjection,
		value.UpdatedBy, value.Version, value.UpdatedAt, value.ID, expectedVersion))
	if errors.Is(err, pgx.ErrNoRows) {
		return BlogPost{}, ErrConcurrentUpdate
	}
	return stored, mapBlogWriteError("unpublish Content blog post", err)
}

func scanBlogPost(row pgx.Row) (BlogPost, error) {
	var value BlogPost
	err := row.Scan(&value.ID, &value.Slug, &value.Title, &value.Status, &value.CreatedBy, &value.UpdatedBy, &value.Version, &value.PublishedAt, &value.UnpublishedAt, &value.CreatedAt, &value.UpdatedAt)
	return value, err
}

func (store *PostgreSQLBlogStore) BlogMetrics(ctx context.Context, postID BlogPostID, visitor *VisitorDigest) (BlogMetrics, error) {
	return scanBlogMetrics(store.db.QueryRow(ctx, blogMetricsQuery, postID, optionalVisitorBytes(visitor)))
}

const blogMetricsQuery = `SELECT m.post_id::text,p.slug,m.views,m.likes,m.updated_at,
    CASE WHEN $2::bytea IS NULL THEN FALSE ELSE EXISTS(
        SELECT 1 FROM content.blog_post_likes l WHERE l.post_id=m.post_id AND l.visitor_digest=$2::bytea
    ) END
    FROM content.blog_post_metrics m JOIN content.blog_posts p ON p.id=m.post_id WHERE m.post_id=$1::uuid`

func scanBlogMetrics(row pgx.Row) (BlogMetrics, error) {
	var value BlogMetrics
	err := row.Scan(&value.PostID, &value.Slug, &value.Views, &value.Likes, &value.UpdatedAt, &value.Liked)
	return value, err
}

func (store *PostgreSQLBlogStore) TrackBlogView(ctx context.Context, postID BlogPostID, visitor VisitorDigest, now time.Time) (BlogMetrics, error) {
	var value BlogMetrics
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		tag, err := tx.Exec(ctx, `INSERT INTO content.blog_post_viewers (post_id,visitor_digest,last_counted_on,first_seen_at,last_seen_at)
            VALUES ($1::uuid,$2,$3,$4,$4)
            ON CONFLICT (post_id,visitor_digest) DO UPDATE SET last_counted_on=EXCLUDED.last_counted_on,last_seen_at=EXCLUDED.last_seen_at
            WHERE content.blog_post_viewers.last_counted_on < EXCLUDED.last_counted_on`, postID, visitor.Bytes(), now.Format("2006-01-02"), now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			if _, err := tx.Exec(ctx, `UPDATE content.blog_post_metrics SET views=views+1,updated_at=$2 WHERE post_id=$1::uuid`, postID, now); err != nil {
				return err
			}
		}
		value, err = scanBlogMetrics(tx.QueryRow(ctx, blogMetricsQuery, postID, visitor.Bytes()))
		return err
	})
	return value, mapBlogWriteError("track Content blog view", err)
}

func (store *PostgreSQLBlogStore) SetBlogPostLike(ctx context.Context, postID BlogPostID, visitor VisitorDigest, liked bool, now time.Time) (BlogMetrics, error) {
	var value BlogMetrics
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var tag pgconn.CommandTag
		var err error
		if liked {
			tag, err = tx.Exec(ctx, `INSERT INTO content.blog_post_likes (post_id,visitor_digest,created_at) VALUES ($1::uuid,$2,$3) ON CONFLICT DO NOTHING`, postID, visitor.Bytes(), now)
		} else {
			tag, err = tx.Exec(ctx, `DELETE FROM content.blog_post_likes WHERE post_id=$1::uuid AND visitor_digest=$2`, postID, visitor.Bytes())
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			delta := int64(1)
			if !liked {
				delta = -1
			}
			if _, err := tx.Exec(ctx, `UPDATE content.blog_post_metrics SET likes=likes+$2,updated_at=$3 WHERE post_id=$1::uuid`, postID, delta, now); err != nil {
				return err
			}
		}
		value, err = scanBlogMetrics(tx.QueryRow(ctx, blogMetricsQuery, postID, visitor.Bytes()))
		return err
	})
	return value, mapBlogWriteError("set Content blog post like", err)
}

const blogCommentProjection = `c.id::text,c.post_id::text,p.slug,c.parent_id::text,c.root_id::text,c.depth,
    c.author_user_id::text,c.author_visitor_digest,c.display_name,r.body,c.current_revision_id::text,
    c.public_revision_id::text,r.revision_number,c.moderation_status,c.hidden_at,c.hidden_by_user_id::text,
    (SELECT COUNT(*) FROM content.blog_comment_likes l WHERE l.comment_id=c.id),
    CASE WHEN $2::bytea IS NULL THEN FALSE ELSE EXISTS(SELECT 1 FROM content.blog_comment_likes l WHERE l.comment_id=c.id AND l.visitor_digest=$2::bytea) END,
    c.version,c.created_at,c.updated_at`

func (store *PostgreSQLBlogStore) PublicBlogComments(ctx context.Context, postID BlogPostID, visitor *VisitorDigest, limit, offset int) (BlogCommentPage, error) {
	filter := `c.post_id=$1::uuid AND c.public_revision_id IS NOT NULL AND c.hidden_at IS NULL`
	countQuery := `SELECT COUNT(*) FROM content.blog_comments c WHERE ` + filter
	query := `SELECT ` + blogCommentProjection + ` FROM content.blog_comments c
        JOIN content.blog_posts p ON p.id=c.post_id
        JOIN content.blog_comment_revisions r ON r.id=c.public_revision_id
        WHERE ` + filter + ` ORDER BY c.created_at,c.id LIMIT $3 OFFSET $4`
	return store.blogCommentPage(ctx, countQuery, query, postID, visitor, limit, offset)
}

func (store *PostgreSQLBlogStore) ModerationComments(ctx context.Context, status *BlogCommentStatus, limit, offset int) (BlogCommentPage, error) {
	statusValue := ""
	if status != nil {
		statusValue = string(*status)
	}
	filter := `($1::text='' OR c.moderation_status=$1)`
	countQuery := `SELECT COUNT(*) FROM content.blog_comments c WHERE ` + filter
	query := `SELECT ` + blogCommentProjection + ` FROM content.blog_comments c
        JOIN content.blog_posts p ON p.id=c.post_id
        JOIN content.blog_comment_revisions r ON r.id=c.current_revision_id
        WHERE ` + filter + ` ORDER BY c.updated_at DESC,c.id LIMIT $3 OFFSET $4`
	return store.blogCommentPage(ctx, countQuery, query, statusValue, nil, limit, offset)
}

func (store *PostgreSQLBlogStore) blogCommentPage(ctx context.Context, countQuery, query string, filter any, visitor *VisitorDigest, limit, offset int) (BlogCommentPage, error) {
	value := BlogCommentPage{Limit: limit, Offset: offset}
	if err := store.db.QueryRow(ctx, countQuery, filter).Scan(&value.Total); err != nil {
		return BlogCommentPage{}, fmt.Errorf("count Content blog comments: %w", err)
	}
	rows, err := store.db.Query(ctx, query, filter, optionalVisitorBytes(visitor), limit, offset)
	if err != nil {
		return BlogCommentPage{}, fmt.Errorf("list Content blog comments: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		item, scanErr := scanBlogComment(rows)
		if scanErr != nil {
			return BlogCommentPage{}, fmt.Errorf("scan Content blog comment: %w", scanErr)
		}
		value.Items = append(value.Items, item)
	}
	if err := rows.Err(); err != nil {
		return BlogCommentPage{}, fmt.Errorf("iterate Content blog comments: %w", err)
	}
	return value, nil
}

func (store *PostgreSQLBlogStore) BlogComment(ctx context.Context, id BlogCommentID) (BlogComment, error) {
	query := `SELECT ` + blogCommentProjection + ` FROM content.blog_comments c
        JOIN content.blog_posts p ON p.id=c.post_id
        JOIN content.blog_comment_revisions r ON r.id=c.current_revision_id WHERE c.id=$1::uuid`
	value, err := scanBlogComment(store.db.QueryRow(ctx, query, id, nil))
	if errors.Is(err, pgx.ErrNoRows) {
		return BlogComment{}, ErrBlogCommentNotFound
	}
	if err != nil {
		return BlogComment{}, fmt.Errorf("read Content blog comment: %w", err)
	}
	return value, nil
}

func scanBlogComment(row pgx.Row) (BlogComment, error) {
	var value BlogComment
	var parentID, authorUserID, publicRevisionID, hiddenBy *string
	var authorDigest []byte
	err := row.Scan(&value.ID, &value.PostID, &value.Slug, &parentID, &value.RootID, &value.Depth,
		&authorUserID, &authorDigest, &value.DisplayName, &value.Body, &value.CurrentRevisionID,
		&publicRevisionID, &value.RevisionNumber, &value.Status, &value.HiddenAt, &hiddenBy,
		&value.Likes, &value.Liked, &value.Version, &value.CreatedAt, &value.UpdatedAt)
	if err != nil {
		return BlogComment{}, err
	}
	if parentID != nil {
		converted := BlogCommentID(*parentID)
		value.ParentID = &converted
	}
	if authorUserID != nil {
		converted := UserID(*authorUserID)
		value.AuthorUserID = &converted
	}
	if len(authorDigest) == 32 {
		var converted VisitorDigest
		copy(converted[:], authorDigest)
		value.AuthorVisitorDigest = &converted
	}
	if publicRevisionID != nil {
		converted := BlogRevisionID(*publicRevisionID)
		value.PublicRevisionID = &converted
	}
	if hiddenBy != nil {
		converted := UserID(*hiddenBy)
		value.HiddenBy = &converted
	}
	return value, nil
}

func (store *PostgreSQLBlogStore) SubmitBlogComment(ctx context.Context, value BlogComment, revisionID BlogRevisionID) (BlogComment, error) {
	var stored BlogComment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		userID, visitor := blogAuthorValues(value.AuthorUserID, value.AuthorVisitorDigest)
		_, err := tx.Exec(ctx, `INSERT INTO content.blog_comments (
            id,post_id,parent_id,root_id,depth,author_user_id,author_visitor_digest,display_name,
            current_revision_id,public_revision_id,moderation_status,version,created_at,updated_at
        ) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6::uuid,$7,$8,$9::uuid,NULL,'pending',1,$10,$10)`,
			value.ID, value.PostID, value.ParentID, value.RootID, value.Depth, userID, visitor, value.DisplayName, revisionID, value.CreatedAt)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO content.blog_comment_revisions (id,comment_id,revision_number,body,editor_user_id,editor_visitor_digest,created_at) VALUES ($1::uuid,$2::uuid,1,$3,$4::uuid,$5,$6)`, revisionID, value.ID, value.Body, userID, visitor, value.CreatedAt); err != nil {
			return err
		}
		payload, err := json.Marshal(map[string]any{"operation": "comment_created", "commentId": value.ID, "postId": value.PostID, "parentId": value.ParentID, "status": value.Status})
		if err != nil {
			return err
		}
		if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{Type: commentCreatedEventType, Version: 1, Source: contentEventSource, Subject: string(value.ID), Payload: payload, OccurredAt: value.CreatedAt}); err != nil {
			return err
		}
		stored, err = scanBlogComment(tx.QueryRow(ctx, `SELECT `+blogCommentProjection+` FROM content.blog_comments c JOIN content.blog_posts p ON p.id=c.post_id JOIN content.blog_comment_revisions r ON r.id=c.current_revision_id WHERE c.id=$1::uuid`, value.ID, optionalVisitorBytes(value.AuthorVisitorDigest)))
		return err
	})
	return stored, mapBlogWriteError("submit Content blog comment", err)
}

func (store *PostgreSQLBlogStore) EditBlogComment(ctx context.Context, value BlogComment, revisionID BlogRevisionID, body string, expectedVersion int64) (BlogComment, error) {
	var stored BlogComment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		userID, visitor := blogAuthorValues(value.AuthorUserID, value.AuthorVisitorDigest)
		if _, err := tx.Exec(ctx, `INSERT INTO content.blog_comment_revisions (id,comment_id,revision_number,body,editor_user_id,editor_visitor_digest,created_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5::uuid,$6,$7)`, revisionID, value.ID, value.RevisionNumber, body, userID, visitor, value.UpdatedAt); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE content.blog_comments SET current_revision_id=$1::uuid,moderation_status='pending',version=$2,updated_at=$3 WHERE id=$4::uuid AND version=$5`, revisionID, value.Version, value.UpdatedAt, value.ID, expectedVersion)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConcurrentUpdate
		}
		stored, err = scanBlogComment(tx.QueryRow(ctx, `SELECT `+blogCommentProjection+` FROM content.blog_comments c JOIN content.blog_posts p ON p.id=c.post_id JOIN content.blog_comment_revisions r ON r.id=c.current_revision_id WHERE c.id=$1::uuid`, value.ID, optionalVisitorBytes(value.AuthorVisitorDigest)))
		return err
	})
	return stored, mapBlogWriteError("edit Content blog comment", err)
}

func (store *PostgreSQLBlogStore) SetBlogCommentLike(ctx context.Context, id BlogCommentID, visitor VisitorDigest, liked bool, now time.Time) (BlogComment, error) {
	var value BlogComment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var err error
		if liked {
			_, err = tx.Exec(ctx, `INSERT INTO content.blog_comment_likes (comment_id,visitor_digest,created_at) VALUES ($1::uuid,$2,$3) ON CONFLICT DO NOTHING`, id, visitor.Bytes(), now)
		} else {
			_, err = tx.Exec(ctx, `DELETE FROM content.blog_comment_likes WHERE comment_id=$1::uuid AND visitor_digest=$2`, id, visitor.Bytes())
		}
		if err != nil {
			return err
		}
		value, err = scanBlogComment(tx.QueryRow(ctx, `SELECT `+blogCommentProjection+` FROM content.blog_comments c JOIN content.blog_posts p ON p.id=c.post_id JOIN content.blog_comment_revisions r ON r.id=c.current_revision_id WHERE c.id=$1::uuid`, id, visitor.Bytes()))
		return err
	})
	return value, mapBlogWriteError("set Content blog comment like", err)
}

func (store *PostgreSQLBlogStore) ModerateBlogComment(ctx context.Context, value BlogComment, record BlogModerationRecord, expectedVersion int64) (BlogComment, error) {
	var stored BlogComment
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `INSERT INTO content.blog_comment_moderation_decisions (id,comment_id,revision_id,decision,reason,decided_by_user_id,decided_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$5,$6::uuid,$7)`, record.ID, record.CommentID, record.RevisionID, record.Decision, record.Reason, record.DecidedBy, record.DecidedAt); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE content.blog_comments SET public_revision_id=$1::uuid,moderation_status=$2,hidden_at=$3,hidden_by_user_id=$4::uuid,version=$5,updated_at=$6 WHERE id=$7::uuid AND version=$8`, value.PublicRevisionID, value.Status, value.HiddenAt, value.HiddenBy, value.Version, value.UpdatedAt, value.ID, expectedVersion)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConcurrentUpdate
		}
		payload, err := json.Marshal(map[string]any{"operation": "comment_moderated", "commentId": value.ID, "postId": value.PostID, "revisionId": record.RevisionID, "decision": record.Decision, "status": value.Status})
		if err != nil {
			return err
		}
		if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{Type: commentModeratedEventType, Version: 1, Source: contentEventSource, Subject: string(value.ID), Payload: payload, OccurredAt: record.DecidedAt}); err != nil {
			return err
		}
		stored, err = scanBlogComment(tx.QueryRow(ctx, `SELECT `+blogCommentProjection+` FROM content.blog_comments c JOIN content.blog_posts p ON p.id=c.post_id JOIN content.blog_comment_revisions r ON r.id=c.current_revision_id WHERE c.id=$1::uuid`, value.ID, nil))
		return err
	})
	return stored, mapBlogWriteError("moderate Content blog comment", err)
}

func (store *PostgreSQLBlogStore) BlogStats(ctx context.Context, limit, offset int) (BlogStatsPage, error) {
	value := BlogStatsPage{Limit: limit, Offset: offset}
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM content.blog_posts`).Scan(&value.Total); err != nil {
		return BlogStatsPage{}, fmt.Errorf("count Content blog stats: %w", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+qualifiedBlogPostProjection+`,m.views,m.likes,
        COUNT(c.id) FILTER (WHERE c.moderation_status='pending'),
        COUNT(c.id) FILTER (WHERE c.public_revision_id IS NOT NULL AND c.hidden_at IS NULL),
        COUNT(c.id) FILTER (WHERE c.hidden_at IS NOT NULL),
        COUNT(c.id) FILTER (WHERE c.moderation_status='rejected')
        FROM content.blog_posts p JOIN content.blog_post_metrics m ON m.post_id=p.id
        LEFT JOIN content.blog_comments c ON c.post_id=p.id
        GROUP BY p.id,m.views,m.likes ORDER BY m.views DESC,m.likes DESC,p.id LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return BlogStatsPage{}, fmt.Errorf("list Content blog stats: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item BlogPostStat
		if err := rows.Scan(&item.Post.ID, &item.Post.Slug, &item.Post.Title, &item.Post.Status, &item.Post.CreatedBy, &item.Post.UpdatedBy, &item.Post.Version, &item.Post.PublishedAt, &item.Post.UnpublishedAt, &item.Post.CreatedAt, &item.Post.UpdatedAt, &item.Views, &item.Likes, &item.PendingComments, &item.PublicComments, &item.HiddenComments, &item.RejectedComments); err != nil {
			return BlogStatsPage{}, fmt.Errorf("scan Content blog stats: %w", err)
		}
		value.Items = append(value.Items, item)
	}
	return value, rows.Err()
}

func optionalVisitorBytes(value *VisitorDigest) any {
	if value == nil {
		return nil
	}
	return value.Bytes()
}

func blogAuthorValues(user *UserID, visitor *VisitorDigest) (any, any) {
	if user != nil {
		return *user, nil
	}
	return nil, visitor.Bytes()
}

func mapBlogWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrConcurrentUpdate) {
		return err
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.ConstraintName {
		case "blog_posts_slug_key":
			return ErrBlogPostSlugExists
		}
		if pgErr.Code == "23514" || pgErr.Code == "23502" || pgErr.Code == "23503" || pgErr.Code == "23505" {
			return fmt.Errorf("%w: database rejected Content blog state", ErrInvalidModel)
		}
	}
	return fmt.Errorf("%s: %w", operation, err)
}
