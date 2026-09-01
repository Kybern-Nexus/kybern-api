package content

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type BlogStore interface {
	BlogPost(context.Context, BlogPostID) (BlogPost, error)
	BlogPostBySlug(context.Context, string, bool) (BlogPost, error)
	CreateBlogPost(context.Context, BlogPost) (BlogPost, error)
	UpdateBlogPost(context.Context, BlogPost, int64) (BlogPost, error)
	PublishBlogPost(context.Context, BlogPost, int64) (BlogPost, error)
	UnpublishBlogPost(context.Context, BlogPost, int64) (BlogPost, error)
	BlogMetrics(context.Context, BlogPostID, *VisitorDigest) (BlogMetrics, error)
	TrackBlogView(context.Context, BlogPostID, VisitorDigest, time.Time) (BlogMetrics, error)
	SetBlogPostLike(context.Context, BlogPostID, VisitorDigest, bool, time.Time) (BlogMetrics, error)
	PublicBlogComments(context.Context, BlogPostID, *VisitorDigest, int, int) (BlogCommentPage, error)
	BlogComment(context.Context, BlogCommentID) (BlogComment, error)
	SubmitBlogComment(context.Context, BlogComment, BlogRevisionID) (BlogComment, error)
	EditBlogComment(context.Context, BlogComment, BlogRevisionID, string, int64) (BlogComment, error)
	SetBlogCommentLike(context.Context, BlogCommentID, VisitorDigest, bool, time.Time) (BlogComment, error)
	ModerationComments(context.Context, *BlogCommentStatus, int, int) (BlogCommentPage, error)
	ModerateBlogComment(context.Context, BlogComment, BlogModerationRecord, int64) (BlogComment, error)
	BlogStats(context.Context, int, int) (BlogStatsPage, error)
}

type BlogService struct {
	store      BlogStore
	authorizer Authorizer
	ids        IDGenerator
	clock      Clock
}

func NewBlogService(store BlogStore, authorizer Authorizer, ids IDGenerator, clock Clock) (*BlogService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrUnavailable
	}
	return &BlogService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func NewPostgreSQLBlogService(db Database, authorizer Authorizer) (*BlogService, error) {
	if db == nil {
		return nil, ErrUnavailable
	}
	return NewBlogService(NewPostgreSQLBlogStore(db), authorizer, randomIDGenerator{}, utcClock{})
}

func (service *BlogService) CreatePost(ctx context.Context, input CreateBlogPostInput) (BlogPost, error) {
	if err := service.require(ctx, input.ActorID, PermissionManage); err != nil {
		return BlogPost{}, err
	}
	if err := validateBlogPostDraft(input.Slug, input.Title); err != nil {
		return BlogPost{}, err
	}
	now, err := service.now()
	if err != nil {
		return BlogPost{}, err
	}
	value := BlogPost{ID: BlogPostID(service.ids.NewID()), Slug: input.Slug, Title: input.Title, Status: BlogPostStatusDraft, CreatedBy: input.ActorID, UpdatedBy: input.ActorID, Version: 1, CreatedAt: now, UpdatedAt: now}
	stored, err := service.store.CreateBlogPost(ctx, value)
	return stored, service.failure("create blog post", err)
}

func (service *BlogService) UpdatePost(ctx context.Context, input UpdateBlogPostInput) (BlogPost, error) {
	if err := service.require(ctx, input.ActorID, PermissionManage); err != nil {
		return BlogPost{}, err
	}
	if err := validateBlogPostID(input.PostID); err != nil {
		return BlogPost{}, err
	}
	if err := validateVersion(input.ExpectedVersion, false); err != nil {
		return BlogPost{}, err
	}
	if err := validateBlogPostDraft(input.Slug, input.Title); err != nil {
		return BlogPost{}, err
	}
	current, err := service.store.BlogPost(ctx, input.PostID)
	if err != nil {
		return BlogPost{}, service.failure("read blog post before update", err)
	}
	if current.Version != input.ExpectedVersion {
		return BlogPost{}, ErrConcurrentUpdate
	}
	if current.Status == BlogPostStatusPublished {
		return BlogPost{}, blogInvalidState("unpublish a blog post before changing its manifest")
	}
	now, err := service.now()
	if err != nil {
		return BlogPost{}, err
	}
	current.Slug, current.Title, current.UpdatedBy = input.Slug, input.Title, input.ActorID
	current.Version, current.UpdatedAt = current.Version+1, now
	stored, err := service.store.UpdateBlogPost(ctx, current, input.ExpectedVersion)
	return stored, service.failure("update blog post", err)
}

func (service *BlogService) PublishPost(ctx context.Context, input BlogPostMutationInput) (BlogPost, error) {
	return service.changePostStatus(ctx, input, BlogPostStatusPublished)
}

func (service *BlogService) UnpublishPost(ctx context.Context, input BlogPostMutationInput) (BlogPost, error) {
	return service.changePostStatus(ctx, input, BlogPostStatusUnpublished)
}

func (service *BlogService) changePostStatus(ctx context.Context, input BlogPostMutationInput, target BlogPostStatus) (BlogPost, error) {
	if err := service.require(ctx, input.ActorID, PermissionManage); err != nil {
		return BlogPost{}, err
	}
	if err := validateBlogPostID(input.PostID); err != nil {
		return BlogPost{}, err
	}
	if err := validateVersion(input.ExpectedVersion, false); err != nil {
		return BlogPost{}, err
	}
	current, err := service.store.BlogPost(ctx, input.PostID)
	if err != nil {
		return BlogPost{}, service.failure("read blog post before lifecycle change", err)
	}
	if current.Version != input.ExpectedVersion {
		return BlogPost{}, ErrConcurrentUpdate
	}
	now, err := service.now()
	if err != nil {
		return BlogPost{}, err
	}
	current.Version, current.UpdatedBy, current.UpdatedAt = current.Version+1, input.ActorID, now
	switch target {
	case BlogPostStatusPublished:
		if current.Status == BlogPostStatusPublished {
			return BlogPost{}, blogInvalidState("blog post is already published")
		}
		current.Status, current.PublishedAt, current.UnpublishedAt = target, &now, nil
		current, err = service.store.PublishBlogPost(ctx, current, input.ExpectedVersion)
	case BlogPostStatusUnpublished:
		if current.Status != BlogPostStatusPublished {
			return BlogPost{}, blogInvalidState("only a published blog post can be unpublished")
		}
		current.Status, current.UnpublishedAt = target, &now
		current, err = service.store.UnpublishBlogPost(ctx, current, input.ExpectedVersion)
	}
	return current, service.failure("change blog post lifecycle", err)
}

func (service *BlogService) Metrics(ctx context.Context, slug string, visitor *VisitorDigest) (BlogMetrics, error) {
	post, err := service.publishedPost(ctx, slug)
	if err != nil {
		return BlogMetrics{}, err
	}
	value, err := service.store.BlogMetrics(ctx, post.ID, visitor)
	return value, service.failure("read blog metrics", err)
}

func (service *BlogService) TrackView(ctx context.Context, slug string, visitor VisitorDigest) (BlogMetrics, error) {
	post, err := service.publishedPost(ctx, slug)
	if err != nil {
		return BlogMetrics{}, err
	}
	now, err := service.now()
	if err != nil {
		return BlogMetrics{}, err
	}
	value, err := service.store.TrackBlogView(ctx, post.ID, visitor, now)
	return value, service.failure("track blog view", err)
}

func (service *BlogService) SetPostLike(ctx context.Context, slug string, visitor VisitorDigest, liked bool) (BlogMetrics, error) {
	post, err := service.publishedPost(ctx, slug)
	if err != nil {
		return BlogMetrics{}, err
	}
	now, err := service.now()
	if err != nil {
		return BlogMetrics{}, err
	}
	value, err := service.store.SetBlogPostLike(ctx, post.ID, visitor, liked, now)
	return value, service.failure("set blog post like", err)
}

func (service *BlogService) PublicComments(ctx context.Context, slug string, visitor *VisitorDigest, limit, offset int) (BlogCommentPage, error) {
	if err := validatePage(limit, offset); err != nil {
		return BlogCommentPage{}, err
	}
	post, err := service.publishedPost(ctx, slug)
	if err != nil {
		return BlogCommentPage{}, err
	}
	value, err := service.store.PublicBlogComments(ctx, post.ID, visitor, limit, offset)
	return value, service.failure("list public blog comments", err)
}

func (service *BlogService) SubmitComment(ctx context.Context, input SubmitBlogCommentInput) (BlogComment, error) {
	if err := validateBlogCommentDraft(input.DisplayName, input.Body); err != nil {
		return BlogComment{}, err
	}
	if err := validateBlogAuthor(input.AuthorUserID, input.VisitorDigest); err != nil {
		return BlogComment{}, err
	}
	post, err := service.publishedPost(ctx, input.Slug)
	if err != nil {
		return BlogComment{}, err
	}
	id := BlogCommentID(service.ids.NewID())
	comment := BlogComment{ID: id, PostID: post.ID, Slug: post.Slug, RootID: id, DisplayName: input.DisplayName, AuthorUserID: input.AuthorUserID, AuthorVisitorDigest: input.VisitorDigest, Body: input.Body, Status: BlogCommentStatusPending, Version: 1}
	if input.ParentID != nil {
		if err := validateBlogCommentID(*input.ParentID); err != nil {
			return BlogComment{}, err
		}
		parent, parentErr := service.store.BlogComment(ctx, *input.ParentID)
		if parentErr != nil {
			return BlogComment{}, service.failure("read parent blog comment", parentErr)
		}
		if parent.PostID != post.ID || !parent.Public() || parent.Depth >= maximumCommentDepth {
			return BlogComment{}, blogInvalidState("reply parent is unavailable or exceeds maximum depth")
		}
		comment.ParentID, comment.RootID, comment.Depth = input.ParentID, parent.RootID, parent.Depth+1
	}
	now, err := service.now()
	if err != nil {
		return BlogComment{}, err
	}
	comment.CurrentRevisionID = BlogRevisionID(service.ids.NewID())
	comment.RevisionNumber, comment.CreatedAt, comment.UpdatedAt = 1, now, now
	stored, err := service.store.SubmitBlogComment(ctx, comment, comment.CurrentRevisionID)
	return stored, service.failure("submit blog comment", err)
}

func (service *BlogService) EditComment(ctx context.Context, input EditBlogCommentInput) (BlogComment, error) {
	if err := validateBlogCommentID(input.CommentID); err != nil {
		return BlogComment{}, err
	}
	if err := validateVersion(input.ExpectedVersion, false); err != nil {
		return BlogComment{}, err
	}
	if err := validateBlogCommentBody(input.Body); err != nil {
		return BlogComment{}, err
	}
	if err := validateBlogAuthor(input.AuthorUserID, input.VisitorDigest); err != nil {
		return BlogComment{}, err
	}
	current, err := service.store.BlogComment(ctx, input.CommentID)
	if err != nil {
		return BlogComment{}, service.failure("read blog comment before edit", err)
	}
	if current.Version != input.ExpectedVersion {
		return BlogComment{}, ErrConcurrentUpdate
	}
	if !sameBlogAuthor(current, input.AuthorUserID, input.VisitorDigest) {
		return BlogComment{}, ErrBlogOwnership
	}
	post, err := service.publishedPost(ctx, current.Slug)
	if err != nil {
		return BlogComment{}, err
	}
	if post.ID != current.PostID {
		return BlogComment{}, ErrBlogCommentNotFound
	}
	now, err := service.now()
	if err != nil {
		return BlogComment{}, err
	}
	current.Body, current.CurrentRevisionID = input.Body, BlogRevisionID(service.ids.NewID())
	current.RevisionNumber, current.Status = current.RevisionNumber+1, BlogCommentStatusPending
	current.Version, current.UpdatedAt = current.Version+1, now
	stored, err := service.store.EditBlogComment(ctx, current, current.CurrentRevisionID, input.Body, input.ExpectedVersion)
	return stored, service.failure("edit blog comment", err)
}

func (service *BlogService) SetCommentLike(ctx context.Context, id BlogCommentID, visitor VisitorDigest, liked bool) (BlogComment, error) {
	if err := validateBlogCommentID(id); err != nil {
		return BlogComment{}, err
	}
	comment, err := service.store.BlogComment(ctx, id)
	if err != nil {
		return BlogComment{}, service.failure("read blog comment before like", err)
	}
	if !comment.Public() {
		return BlogComment{}, ErrBlogCommentNotFound
	}
	post, err := service.publishedPost(ctx, comment.Slug)
	if err != nil {
		return BlogComment{}, err
	}
	if post.ID != comment.PostID {
		return BlogComment{}, ErrBlogCommentNotFound
	}
	now, err := service.now()
	if err != nil {
		return BlogComment{}, err
	}
	value, err := service.store.SetBlogCommentLike(ctx, id, visitor, liked, now)
	return value, service.failure("set blog comment like", err)
}

func (service *BlogService) ModerationComments(ctx context.Context, actor UserID, status *BlogCommentStatus, limit, offset int) (BlogCommentPage, error) {
	if err := service.require(ctx, actor, PermissionCommentModerate); err != nil {
		return BlogCommentPage{}, err
	}
	if status != nil && !status.Valid() {
		return BlogCommentPage{}, invalidField("status", "is unsupported")
	}
	if err := validatePage(limit, offset); err != nil {
		return BlogCommentPage{}, err
	}
	value, err := service.store.ModerationComments(ctx, status, limit, offset)
	return value, service.failure("list blog moderation comments", err)
}

func (service *BlogService) ModerateComment(ctx context.Context, input ModerateBlogCommentInput) (BlogComment, error) {
	if err := service.require(ctx, input.ActorID, PermissionCommentModerate); err != nil {
		return BlogComment{}, err
	}
	if err := validateBlogCommentID(input.CommentID); err != nil {
		return BlogComment{}, err
	}
	if err := validateVersion(input.ExpectedVersion, false); err != nil {
		return BlogComment{}, err
	}
	if err := validateModeration(input.Decision, input.Reason); err != nil {
		return BlogComment{}, err
	}
	current, err := service.store.BlogComment(ctx, input.CommentID)
	if err != nil {
		return BlogComment{}, service.failure("read blog comment before moderation", err)
	}
	if current.Version != input.ExpectedVersion {
		return BlogComment{}, ErrConcurrentUpdate
	}
	now, err := service.now()
	if err != nil {
		return BlogComment{}, err
	}
	switch input.Decision {
	case BlogModerationApprove:
		if current.Status != BlogCommentStatusPending {
			return BlogComment{}, blogInvalidState("only a pending comment revision can be approved")
		}
		if current.HiddenAt != nil {
			return BlogComment{}, blogInvalidState("restore a hidden comment before approval")
		}
		current.Status = BlogCommentStatusApproved
		public := current.CurrentRevisionID
		current.PublicRevisionID = &public
	case BlogModerationReject:
		if current.Status != BlogCommentStatusPending {
			return BlogComment{}, blogInvalidState("only a pending comment revision can be rejected")
		}
		current.Status = BlogCommentStatusRejected
	case BlogModerationHide:
		if !current.Public() {
			return BlogComment{}, blogInvalidState("only a public comment can be hidden")
		}
		current.HiddenAt, current.HiddenBy = &now, userPointer(input.ActorID)
	case BlogModerationRestore:
		if current.HiddenAt == nil || current.PublicRevisionID == nil {
			return BlogComment{}, blogInvalidState("only a hidden public comment can be restored")
		}
		current.HiddenAt, current.HiddenBy = nil, nil
	}
	current.Version, current.UpdatedAt = current.Version+1, now
	record := BlogModerationRecord{ID: BlogDecisionID(service.ids.NewID()), CommentID: current.ID, RevisionID: current.CurrentRevisionID, Decision: input.Decision, Reason: input.Reason, DecidedBy: input.ActorID, DecidedAt: now}
	stored, err := service.store.ModerateBlogComment(ctx, current, record, input.ExpectedVersion)
	return stored, service.failure("moderate blog comment", err)
}

func (service *BlogService) Stats(ctx context.Context, actor UserID, limit, offset int) (BlogStatsPage, error) {
	if err := service.require(ctx, actor, PermissionCommentModerate); err != nil {
		return BlogStatsPage{}, err
	}
	if err := validatePage(limit, offset); err != nil {
		return BlogStatsPage{}, err
	}
	value, err := service.store.BlogStats(ctx, limit, offset)
	return value, service.failure("read blog administration statistics", err)
}

func (service *BlogService) publishedPost(ctx context.Context, slug string) (BlogPost, error) {
	if !blogSlugPattern.MatchString(slug) || len(slug) < 2 || len(slug) > 180 {
		return BlogPost{}, invalidField("slug", "is invalid")
	}
	value, err := service.store.BlogPostBySlug(ctx, slug, true)
	return value, service.failure("read published blog post", err)
}

func (service *BlogService) require(ctx context.Context, actor UserID, permission string) error {
	if err := validateUserID(actor); err != nil {
		return err
	}
	allowed, err := service.authorizer.HasPermission(ctx, actor, permission)
	if err != nil {
		return fmt.Errorf("%w: authorize %s: %v", ErrUnavailable, permission, err)
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}

func (service *BlogService) now() (time.Time, error) {
	value := service.clock.Now().UTC()
	if value.IsZero() {
		return time.Time{}, ErrUnavailable
	}
	return value, nil
}

func (service *BlogService) failure(operation string, err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{ErrInvalidModel, ErrForbidden, ErrConflict, ErrConcurrentUpdate, ErrBlogPostSlugExists, ErrBlogPostNotFound, ErrBlogCommentNotFound, ErrBlogOwnership} {
		if errors.Is(err, known) {
			return err
		}
	}
	return fmt.Errorf("%w: %s: %v", ErrUnavailable, operation, err)
}

func sameBlogAuthor(comment BlogComment, userID *UserID, visitor *VisitorDigest) bool {
	if userID != nil && comment.AuthorUserID != nil {
		return *userID == *comment.AuthorUserID
	}
	if visitor != nil && comment.AuthorVisitorDigest != nil {
		return *visitor == *comment.AuthorVisitorDigest
	}
	return false
}
