package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/Kybern-Nexus/kybern-api/internal/content"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
)

const blogVisitorHeader = "X-Content-Visitor"

var ErrInvalidBlogAPI = errors.New("invalid Gateway Content blog API")

type BlogUseCases interface {
	CreatePost(context.Context, content.CreateBlogPostInput) (content.BlogPost, error)
	UpdatePost(context.Context, content.UpdateBlogPostInput) (content.BlogPost, error)
	PublishPost(context.Context, content.BlogPostMutationInput) (content.BlogPost, error)
	UnpublishPost(context.Context, content.BlogPostMutationInput) (content.BlogPost, error)
	Metrics(context.Context, string, *content.VisitorDigest) (content.BlogMetrics, error)
	TrackView(context.Context, string, content.VisitorDigest) (content.BlogMetrics, error)
	SetPostLike(context.Context, string, content.VisitorDigest, bool) (content.BlogMetrics, error)
	PublicComments(context.Context, string, *content.VisitorDigest, int, int) (content.BlogCommentPage, error)
	SubmitComment(context.Context, content.SubmitBlogCommentInput) (content.BlogComment, error)
	EditComment(context.Context, content.EditBlogCommentInput) (content.BlogComment, error)
	SetCommentLike(context.Context, content.BlogCommentID, content.VisitorDigest, bool) (content.BlogComment, error)
	ModerationComments(context.Context, content.UserID, *content.BlogCommentStatus, int, int) (content.BlogCommentPage, error)
	ModerateComment(context.Context, content.ModerateBlogCommentInput) (content.BlogComment, error)
	Stats(context.Context, content.UserID, int, int) (content.BlogStatsPage, error)
}

type BlogAPI struct {
	logger   *slog.Logger
	sessions *SessionMiddleware
	blog     BlogUseCases
}

func NewBlogAPI(logger *slog.Logger, sessions *SessionMiddleware, useCases BlogUseCases) (*BlogAPI, error) {
	if logger == nil || sessions == nil || useCases == nil {
		return nil, ErrInvalidBlogAPI
	}
	return &BlogAPI{logger: logger, sessions: sessions, blog: useCases}, nil
}

func (api *BlogAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil {
		return ErrInvalidBlogAPI
	}
	api.route(mux, "GET /v1/content/blog/posts/{slug}/metrics", http.HandlerFunc(api.metrics))
	api.route(mux, "POST /v1/content/blog/posts/{slug}/views", http.HandlerFunc(api.trackView))
	api.route(mux, "PUT /v1/content/blog/posts/{slug}/like", http.HandlerFunc(api.likePost))
	api.route(mux, "DELETE /v1/content/blog/posts/{slug}/like", http.HandlerFunc(api.unlikePost))
	api.route(mux, "GET /v1/content/blog/posts/{slug}/comments", http.HandlerFunc(api.publicComments))
	api.route(mux, "POST /v1/content/blog/posts/{slug}/comments", api.sessions.OptionalMutation(http.HandlerFunc(api.submitComment)))
	api.route(mux, "PUT /v1/content/blog/comments/{commentID}", api.sessions.OptionalMutation(http.HandlerFunc(api.editComment)))
	api.route(mux, "PUT /v1/content/blog/comments/{commentID}/like", http.HandlerFunc(api.likeComment))
	api.route(mux, "DELETE /v1/content/blog/comments/{commentID}/like", http.HandlerFunc(api.unlikeComment))
	api.route(mux, "POST /v1/admin/content/blog/posts", api.sessions.RequireMutation(http.HandlerFunc(api.createPost)))
	api.route(mux, "PUT /v1/admin/content/blog/posts/{postID}", api.sessions.RequireMutation(http.HandlerFunc(api.updatePost)))
	api.route(mux, "POST /v1/admin/content/blog/posts/{postID}/publish", api.sessions.RequireMutation(http.HandlerFunc(api.publishPost)))
	api.route(mux, "POST /v1/admin/content/blog/posts/{postID}/unpublish", api.sessions.RequireMutation(http.HandlerFunc(api.unpublishPost)))
	api.route(mux, "GET /v1/admin/content/blog/comments", api.sessions.Require(http.HandlerFunc(api.moderationComments)))
	api.route(mux, "POST /v1/admin/content/blog/comments/{commentID}/moderation", api.sessions.RequireMutation(http.HandlerFunc(api.moderateComment)))
	api.route(mux, "GET /v1/admin/content/blog/stats", api.sessions.Require(http.HandlerFunc(api.stats)))

	mux.HandleFunc("/v1/content/blog/posts/{slug}/metrics", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/content/blog/posts/{slug}/views", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/content/blog/posts/{slug}/like", methodNotAllowed(http.MethodPut, http.MethodDelete))
	mux.HandleFunc("/v1/content/blog/posts/{slug}/comments", methodNotAllowed(http.MethodGet, http.MethodPost))
	mux.HandleFunc("/v1/content/blog/comments/{commentID}", methodNotAllowed(http.MethodPut))
	mux.HandleFunc("/v1/content/blog/comments/{commentID}/like", methodNotAllowed(http.MethodPut, http.MethodDelete))
	mux.HandleFunc("/v1/admin/content/blog/posts", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/content/blog/posts/{postID}", methodNotAllowed(http.MethodPut))
	mux.HandleFunc("/v1/admin/content/blog/posts/{postID}/publish", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/content/blog/posts/{postID}/unpublish", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/content/blog/comments", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/v1/admin/content/blog/comments/{commentID}/moderation", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("/v1/admin/content/blog/stats", methodNotAllowed(http.MethodGet))
	return nil
}

func (api *BlogAPI) route(mux *http.ServeMux, pattern string, handler http.Handler) {
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		handler.ServeHTTP(w, r)
	}))
}

func (api *BlogAPI) metrics(w http.ResponseWriter, r *http.Request) {
	visitor, ok := optionalBlogVisitor(w, r)
	if !ok {
		return
	}
	value, err := api.blog.Metrics(r.Context(), r.PathValue("slug"), visitor)
	if err != nil {
		api.writeError(w, r, "read_metrics", err)
		return
	}
	WriteSuccess(w, http.StatusOK, blogMetricsResponse(value))
}

func (api *BlogAPI) trackView(w http.ResponseWriter, r *http.Request) {
	visitor, ok := requiredBlogVisitor(w, r)
	if !ok {
		return
	}
	value, err := api.blog.TrackView(r.Context(), r.PathValue("slug"), visitor)
	if err != nil {
		api.writeError(w, r, "track_view", err)
		return
	}
	WriteSuccess(w, http.StatusOK, blogMetricsResponse(value))
}

func (api *BlogAPI) likePost(w http.ResponseWriter, r *http.Request) {
	api.setPostLike(w, r, true)
}

func (api *BlogAPI) unlikePost(w http.ResponseWriter, r *http.Request) {
	api.setPostLike(w, r, false)
}

func (api *BlogAPI) setPostLike(w http.ResponseWriter, r *http.Request, liked bool) {
	visitor, ok := requiredBlogVisitor(w, r)
	if !ok {
		return
	}
	value, err := api.blog.SetPostLike(r.Context(), r.PathValue("slug"), visitor, liked)
	if err != nil {
		api.writeError(w, r, "set_post_like", err)
		return
	}
	WriteSuccess(w, http.StatusOK, blogMetricsResponse(value))
}

func (api *BlogAPI) publicComments(w http.ResponseWriter, r *http.Request) {
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	visitor, ok := optionalBlogVisitor(w, r)
	if !ok {
		return
	}
	page, err := api.blog.PublicComments(r.Context(), r.PathValue("slug"), visitor, limit, offset)
	if err != nil {
		api.writeError(w, r, "list_public_comments", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, blogCommentResponse(item, false))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type submitBlogCommentRequest struct {
	ParentID    *content.BlogCommentID `json:"parentId"`
	DisplayName string                 `json:"displayName"`
	Body        string                 `json:"body"`
}

func (api *BlogAPI) submitComment(w http.ResponseWriter, r *http.Request) {
	var request submitBlogCommentRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	user, visitor, ok := blogAuthor(w, r)
	if !ok {
		return
	}
	value, err := api.blog.SubmitComment(r.Context(), content.SubmitBlogCommentInput{
		Slug: r.PathValue("slug"), ParentID: request.ParentID, DisplayName: request.DisplayName,
		Body: request.Body, AuthorUserID: user, VisitorDigest: visitor,
	})
	if err != nil {
		api.writeError(w, r, "submit_comment", err)
		return
	}
	api.logger.Info("Content blog mutation", append(requestLogAttributes(r), "operation", "submit_comment", "comment_id", value.ID, "post_id", value.PostID)...)
	WriteSuccess(w, http.StatusCreated, blogCommentResponse(value, true))
}

type editBlogCommentRequest struct {
	ExpectedVersion int64  `json:"expectedVersion"`
	Body            string `json:"body"`
}

func (api *BlogAPI) editComment(w http.ResponseWriter, r *http.Request) {
	var request editBlogCommentRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	user, visitor, ok := blogAuthor(w, r)
	if !ok {
		return
	}
	value, err := api.blog.EditComment(r.Context(), content.EditBlogCommentInput{
		CommentID: content.BlogCommentID(r.PathValue("commentID")), ExpectedVersion: request.ExpectedVersion,
		Body: request.Body, AuthorUserID: user, VisitorDigest: visitor,
	})
	if err != nil {
		api.writeError(w, r, "edit_comment", err)
		return
	}
	api.logger.Info("Content blog mutation", append(requestLogAttributes(r), "operation", "edit_comment", "comment_id", value.ID)...)
	WriteSuccess(w, http.StatusOK, blogCommentResponse(value, true))
}

func (api *BlogAPI) likeComment(w http.ResponseWriter, r *http.Request) {
	api.setCommentLike(w, r, true)
}

func (api *BlogAPI) unlikeComment(w http.ResponseWriter, r *http.Request) {
	api.setCommentLike(w, r, false)
}

func (api *BlogAPI) setCommentLike(w http.ResponseWriter, r *http.Request, liked bool) {
	visitor, ok := requiredBlogVisitor(w, r)
	if !ok {
		return
	}
	value, err := api.blog.SetCommentLike(r.Context(), content.BlogCommentID(r.PathValue("commentID")), visitor, liked)
	if err != nil {
		api.writeError(w, r, "set_comment_like", err)
		return
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"commentId": value.ID, "likes": value.Likes, "liked": value.Liked})
}

type blogPostRequest struct {
	Slug  string `json:"slug"`
	Title string `json:"title"`
}

func (api *BlogAPI) createPost(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request blogPostRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	value, err := api.blog.CreatePost(r.Context(), content.CreateBlogPostInput{ActorID: actor, Slug: request.Slug, Title: request.Title})
	if err != nil {
		api.writeError(w, r, "create_post", err)
		return
	}
	api.logAdmin(r, "create_post", actor, "post_id", value.ID)
	WriteSuccess(w, http.StatusCreated, blogPostResponse(value))
}

type updateBlogPostRequest struct {
	ExpectedVersion int64           `json:"expectedVersion"`
	Post            blogPostRequest `json:"post"`
}

func (api *BlogAPI) updatePost(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request updateBlogPostRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	value, err := api.blog.UpdatePost(r.Context(), content.UpdateBlogPostInput{ActorID: actor, PostID: content.BlogPostID(r.PathValue("postID")), ExpectedVersion: request.ExpectedVersion, Slug: request.Post.Slug, Title: request.Post.Title})
	if err != nil {
		api.writeError(w, r, "update_post", err)
		return
	}
	api.logAdmin(r, "update_post", actor, "post_id", value.ID)
	WriteSuccess(w, http.StatusOK, blogPostResponse(value))
}

type blogLifecycleRequest struct {
	ExpectedVersion int64 `json:"expectedVersion"`
}

func (api *BlogAPI) publishPost(w http.ResponseWriter, r *http.Request) {
	api.postLifecycle(w, r, true)
}

func (api *BlogAPI) unpublishPost(w http.ResponseWriter, r *http.Request) {
	api.postLifecycle(w, r, false)
}

func (api *BlogAPI) postLifecycle(w http.ResponseWriter, r *http.Request, publish bool) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request blogLifecycleRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	input := content.BlogPostMutationInput{ActorID: actor, PostID: content.BlogPostID(r.PathValue("postID")), ExpectedVersion: request.ExpectedVersion}
	operation := "unpublish_post"
	var value content.BlogPost
	var err error
	if publish {
		operation = "publish_post"
		value, err = api.blog.PublishPost(r.Context(), input)
	} else {
		value, err = api.blog.UnpublishPost(r.Context(), input)
	}
	if err != nil {
		api.writeError(w, r, operation, err)
		return
	}
	api.logAdmin(r, operation, actor, "post_id", value.ID)
	WriteSuccess(w, http.StatusOK, blogPostResponse(value))
}

func (api *BlogAPI) moderationComments(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	var status *content.BlogCommentStatus
	if raw := r.URL.Query().Get("status"); raw != "" {
		value := content.BlogCommentStatus(raw)
		status = &value
	}
	page, err := api.blog.ModerationComments(r.Context(), actor, status, limit, offset)
	if err != nil {
		api.writeError(w, r, "list_moderation_comments", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, blogCommentResponse(item, true))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

type moderateBlogCommentRequest struct {
	ExpectedVersion int64                          `json:"expectedVersion"`
	Decision        content.BlogModerationDecision `json:"decision"`
	Reason          string                         `json:"reason"`
}

func (api *BlogAPI) moderateComment(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	var request moderateBlogCommentRequest
	if !decodeContentJSON(w, r, &request) {
		return
	}
	value, err := api.blog.ModerateComment(r.Context(), content.ModerateBlogCommentInput{ActorID: actor, CommentID: content.BlogCommentID(r.PathValue("commentID")), ExpectedVersion: request.ExpectedVersion, Decision: request.Decision, Reason: request.Reason})
	if err != nil {
		api.writeError(w, r, "moderate_comment", err)
		return
	}
	api.logAdmin(r, "moderate_comment", actor, "comment_id", value.ID)
	WriteSuccess(w, http.StatusOK, blogCommentResponse(value, true))
}

func (api *BlogAPI) stats(w http.ResponseWriter, r *http.Request) {
	actor, ok := contentPrincipal(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.blog.Stats(r.Context(), actor, limit, offset)
	if err != nil {
		api.writeError(w, r, "read_stats", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, map[string]any{"post": blogPostResponse(item.Post), "views": item.Views, "likes": item.Likes, "pendingComments": item.PendingComments, "publicComments": item.PublicComments, "hiddenComments": item.HiddenComments, "rejectedComments": item.RejectedComments})
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func optionalBlogVisitor(w http.ResponseWriter, r *http.Request) (*content.VisitorDigest, bool) {
	raw := r.Header.Get(blogVisitorHeader)
	if raw == "" {
		return nil, true
	}
	value, err := content.ParseVisitorToken(raw)
	if err != nil {
		writeContentValidation(w)
		return nil, false
	}
	return &value, true
}

func requiredBlogVisitor(w http.ResponseWriter, r *http.Request) (content.VisitorDigest, bool) {
	value, ok := optionalBlogVisitor(w, r)
	if !ok || value == nil {
		if ok {
			writeContentValidation(w)
		}
		return content.VisitorDigest{}, false
	}
	return *value, true
}

func blogAuthor(w http.ResponseWriter, r *http.Request) (*content.UserID, *content.VisitorDigest, bool) {
	if principal, ok := gatewayauth.PrincipalFromContext(r.Context()); ok {
		value := content.UserID(principal.UserID)
		return &value, nil, true
	}
	visitor, ok := requiredBlogVisitor(w, r)
	if !ok {
		return nil, nil, false
	}
	return nil, &visitor, true
}

func (api *BlogAPI) writeError(w http.ResponseWriter, r *http.Request, operation string, err error) {
	switch {
	case errors.Is(err, content.ErrInvalidModel), errors.Is(err, content.ErrBlogVisitorInvalid):
		writeContentValidation(w)
	case errors.Is(err, content.ErrBlogPostNotFound), errors.Is(err, content.ErrBlogCommentNotFound):
		WriteError(w, http.StatusNotFound, APIError{Code: "CONTENT_NOT_FOUND", Message: "The requested Content resource was not found."})
	case errors.Is(err, content.ErrForbidden), errors.Is(err, content.ErrBlogOwnership):
		WriteError(w, http.StatusForbidden, APIError{Code: "CONTENT_FORBIDDEN", Message: "You are not permitted to perform this operation."})
	case errors.Is(err, content.ErrBlogPostSlugExists), errors.Is(err, content.ErrConflict), errors.Is(err, content.ErrConcurrentUpdate):
		WriteError(w, http.StatusConflict, APIError{Code: "CONTENT_CONFLICT", Message: "Content state changed or conflicts with this request."})
	default:
		api.logger.Error("Content blog HTTP operation failed", append(requestLogAttributes(r), "operation", operation, "error", err)...)
		WriteError(w, http.StatusServiceUnavailable, APIError{Code: "CONTENT_UNAVAILABLE", Message: "Content is temporarily unavailable."})
	}
}

func (api *BlogAPI) logAdmin(r *http.Request, operation string, actor content.UserID, key string, value any) {
	api.logger.Info("Content blog administration mutation", append(requestLogAttributes(r), "operation", operation, "actor_id", actor, key, value)...)
}

func blogMetricsResponse(value content.BlogMetrics) map[string]any {
	return map[string]any{"postId": value.PostID, "slug": value.Slug, "views": value.Views, "likes": value.Likes, "liked": value.Liked, "updatedAt": value.UpdatedAt}
}

func blogPostResponse(value content.BlogPost) map[string]any {
	return map[string]any{"id": value.ID, "slug": value.Slug, "title": value.Title, "status": value.Status, "version": value.Version, "publishedAt": value.PublishedAt, "unpublishedAt": value.UnpublishedAt, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
}

func blogCommentResponse(value content.BlogComment, administration bool) map[string]any {
	result := map[string]any{"id": value.ID, "postId": value.PostID, "slug": value.Slug, "parentId": value.ParentID, "rootId": value.RootID, "depth": value.Depth, "displayName": value.DisplayName, "body": value.Body, "likes": value.Likes, "liked": value.Liked, "version": value.Version, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
	if administration {
		result["authorUserId"] = value.AuthorUserID
		result["currentRevisionId"] = value.CurrentRevisionID
		result["publicRevisionId"] = value.PublicRevisionID
		result["revisionNumber"] = value.RevisionNumber
		result["status"] = value.Status
		result["hiddenAt"] = value.HiddenAt
		result["hiddenByUserId"] = value.HiddenBy
	}
	return result
}
