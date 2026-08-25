package content

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	PermissionCommentModerate = "content.comment.moderate"
	maximumCommentDepth       = 3
)

var (
	ErrBlogPostNotFound    = errors.New("Content blog post not found")
	ErrBlogPostSlugExists  = errors.New("Content blog post slug already exists")
	ErrBlogCommentNotFound = errors.New("Content blog comment not found")
	ErrBlogVisitorInvalid  = errors.New("Content visitor token is invalid")
	ErrBlogOwnership       = errors.New("Content comment ownership is invalid")
	blogSlugPattern        = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
)

type BlogPostID string
type BlogCommentID string
type BlogRevisionID string
type BlogDecisionID string

type VisitorDigest [sha256.Size]byte

func ParseVisitorToken(raw string) (VisitorDigest, error) {
	var digest VisitorDigest
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != raw {
		return digest, ErrBlogVisitorInvalid
	}
	return sha256.Sum256(decoded), nil
}

func (digest VisitorDigest) Bytes() []byte { return digest[:] }

type BlogPostStatus string

const (
	BlogPostStatusDraft       BlogPostStatus = "draft"
	BlogPostStatusPublished   BlogPostStatus = "published"
	BlogPostStatusUnpublished BlogPostStatus = "unpublished"
)

func (status BlogPostStatus) Valid() bool {
	return status == BlogPostStatusDraft || status == BlogPostStatusPublished || status == BlogPostStatusUnpublished
}

type BlogCommentStatus string

const (
	BlogCommentStatusPending  BlogCommentStatus = "pending"
	BlogCommentStatusApproved BlogCommentStatus = "approved"
	BlogCommentStatusRejected BlogCommentStatus = "rejected"
)

func (status BlogCommentStatus) Valid() bool {
	return status == BlogCommentStatusPending || status == BlogCommentStatusApproved || status == BlogCommentStatusRejected
}

type BlogModerationDecision string

const (
	BlogModerationApprove BlogModerationDecision = "approve"
	BlogModerationReject  BlogModerationDecision = "reject"
	BlogModerationHide    BlogModerationDecision = "hide"
	BlogModerationRestore BlogModerationDecision = "restore"
)

func (decision BlogModerationDecision) Valid() bool {
	return decision == BlogModerationApprove || decision == BlogModerationReject || decision == BlogModerationHide || decision == BlogModerationRestore
}

type BlogPost struct {
	ID            BlogPostID
	Slug          string
	Title         string
	Status        BlogPostStatus
	CreatedBy     UserID
	UpdatedBy     UserID
	Version       int64
	PublishedAt   *time.Time
	UnpublishedAt *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type BlogMetrics struct {
	PostID    BlogPostID
	Slug      string
	Views     int64
	Likes     int64
	UpdatedAt time.Time
	Liked     bool
}

type BlogComment struct {
	ID                  BlogCommentID
	PostID              BlogPostID
	Slug                string
	ParentID            *BlogCommentID
	RootID              BlogCommentID
	Depth               int
	AuthorUserID        *UserID
	AuthorVisitorDigest *VisitorDigest
	DisplayName         string
	Body                string
	CurrentRevisionID   BlogRevisionID
	PublicRevisionID    *BlogRevisionID
	RevisionNumber      int
	Status              BlogCommentStatus
	HiddenAt            *time.Time
	HiddenBy            *UserID
	Likes               int64
	Liked               bool
	Version             int64
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func (comment BlogComment) Public() bool {
	return comment.PublicRevisionID != nil && comment.HiddenAt == nil
}

type BlogModerationRecord struct {
	ID         BlogDecisionID
	CommentID  BlogCommentID
	RevisionID BlogRevisionID
	Decision   BlogModerationDecision
	Reason     string
	DecidedBy  UserID
	DecidedAt  time.Time
}

type BlogCommentPage struct {
	Items  []BlogComment
	Total  int
	Limit  int
	Offset int
}

type BlogPostStat struct {
	Post             BlogPost
	Views            int64
	Likes            int64
	PendingComments  int64
	PublicComments   int64
	HiddenComments   int64
	RejectedComments int64
}

type BlogStatsPage struct {
	Items  []BlogPostStat
	Total  int
	Limit  int
	Offset int
}

type CreateBlogPostInput struct {
	ActorID UserID
	Slug    string
	Title   string
}

type UpdateBlogPostInput struct {
	ActorID         UserID
	PostID          BlogPostID
	ExpectedVersion int64
	Slug            string
	Title           string
}

type BlogPostMutationInput struct {
	ActorID         UserID
	PostID          BlogPostID
	ExpectedVersion int64
}

type SubmitBlogCommentInput struct {
	Slug          string
	ParentID      *BlogCommentID
	DisplayName   string
	Body          string
	AuthorUserID  *UserID
	VisitorDigest *VisitorDigest
}

type EditBlogCommentInput struct {
	CommentID       BlogCommentID
	ExpectedVersion int64
	Body            string
	AuthorUserID    *UserID
	VisitorDigest   *VisitorDigest
}

type ModerateBlogCommentInput struct {
	ActorID         UserID
	CommentID       BlogCommentID
	ExpectedVersion int64
	Decision        BlogModerationDecision
	Reason          string
}

func validateBlogPostDraft(slug, title string) error {
	if !blogSlugPattern.MatchString(slug) || len(slug) < 2 || len(slug) > 180 {
		return invalidField("slug", "must be a lower-case hyphenated slug between 2 and 180 characters")
	}
	if textInvalid(title, 1, 240) {
		return invalidField("title", "must contain between 1 and 240 trimmed characters")
	}
	return nil
}

func validateBlogPostID(id BlogPostID) error { return validateUUID("blog_post_id", string(id)) }
func validateBlogCommentID(id BlogCommentID) error {
	return validateUUID("blog_comment_id", string(id))
}

func validateBlogCommentDraft(displayName, body string) error {
	if textInvalid(displayName, 1, 100) {
		return invalidField("display_name", "must contain between 1 and 100 trimmed characters")
	}
	return validateBlogCommentBody(body)
}

func validateBlogCommentBody(body string) error {
	if textInvalid(body, 1, 5000) {
		return invalidField("body", "must contain between 1 and 5000 trimmed characters")
	}
	return nil
}

func validateBlogAuthor(userID *UserID, visitor *VisitorDigest) error {
	if (userID == nil) == (visitor == nil) {
		return ErrBlogOwnership
	}
	if userID != nil {
		return validateUserID(*userID)
	}
	return nil
}

func validateModeration(decision BlogModerationDecision, reason string) error {
	if !decision.Valid() || strings.TrimSpace(reason) != reason || len(reason) > 1000 {
		return invalidField("moderation", "contains an unsupported decision or reason")
	}
	if (decision == BlogModerationReject || decision == BlogModerationHide) && reason == "" {
		return invalidField("reason", "is required for rejection or hiding")
	}
	return nil
}

func userPointer(value UserID) *UserID {
	copy := value
	return &copy
}

func blogInvalidState(format string, values ...any) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, values...))
}
