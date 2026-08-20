package academy

import (
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	MaximumDiscussionMedia       = 5
	MaximumDiscussionRevisions   = 20
	maximumDiscussionTitle       = 200
	maximumDiscussionContent     = 30000
	maximumDiscussionRemoval     = 500
	maximumDiscussionObjectKey   = 1024
	maximumDiscussionFilename    = 255
	maximumDiscussionContentType = 127
	MaximumDiscussionMediaBytes  = 25 * 1024 * 1024
)

var discussionSHA256Pattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type DiscussionThreadID string
type DiscussionThreadRevisionID string
type DiscussionReplyID string
type DiscussionReplyRevisionID string
type DiscussionMediaID string
type DiscussionMentionID string
type DiscussionReactionID string
type DiscussionEndorsementID string

type DiscussionCategory string

const (
	DiscussionCategoryLearning  DiscussionCategory = "learning"
	DiscussionCategoryQuestion  DiscussionCategory = "question"
	DiscussionCategoryDebugging DiscussionCategory = "debugging"
)

type DiscussionStatus string

const (
	DiscussionStatusOpen     DiscussionStatus = "open"
	DiscussionStatusResolved DiscussionStatus = "resolved"
	DiscussionStatusRemoved  DiscussionStatus = "removed"
)

type DiscussionEntityType string

const (
	DiscussionEntityThread DiscussionEntityType = "thread"
	DiscussionEntityReply  DiscussionEntityType = "reply"
)

type DiscussionReactionType string

const (
	DiscussionReactionLike       DiscussionReactionType = "like"
	DiscussionReactionHelpful    DiscussionReactionType = "helpful"
	DiscussionReactionInsightful DiscussionReactionType = "insightful"
	DiscussionReactionCelebrate  DiscussionReactionType = "celebrate"
)

type DiscussionThread struct {
	ID                DiscussionThreadID
	CourseID          CourseID
	AuthorUserID      UserID
	Category          DiscussionCategory
	Status            DiscussionStatus
	CurrentRevisionID DiscussionThreadRevisionID
	RevisionCount     int
	ReplyCount        int
	CreatedAt         time.Time
	UpdatedAt         time.Time
	ResolvedByUserID  *UserID
	ResolvedAt        *time.Time
	RemovedByUserID   *UserID
	RemovalReason     string
	RemovedAt         *time.Time
	CurrentRevision   DiscussionThreadRevision
	ReactionCounts    map[DiscussionReactionType]int
	ViewerReactions   []DiscussionReactionType
}

type DiscussionThreadRevision struct {
	ID             DiscussionThreadRevisionID
	ThreadID       DiscussionThreadID
	RevisionNumber int
	Title          string
	Content        string
	CreatedAt      time.Time
	Media          []DiscussionMedia
	Mentions       []DiscussionMention
}

type DiscussionReply struct {
	ID                DiscussionReplyID
	ThreadID          DiscussionThreadID
	CourseID          CourseID
	AuthorUserID      UserID
	Status            DiscussionStatus
	CurrentRevisionID DiscussionReplyRevisionID
	RevisionCount     int
	CreatedAt         time.Time
	UpdatedAt         time.Time
	RemovedByUserID   *UserID
	RemovalReason     string
	RemovedAt         *time.Time
	CurrentRevision   DiscussionReplyRevision
	Endorsement       *DiscussionEndorsement
	ReactionCounts    map[DiscussionReactionType]int
	ViewerReactions   []DiscussionReactionType
}

type DiscussionReplyRevision struct {
	ID             DiscussionReplyRevisionID
	ReplyID        DiscussionReplyID
	RevisionNumber int
	Content        string
	CreatedAt      time.Time
	Media          []DiscussionMedia
	Mentions       []DiscussionMention
}

type DiscussionMedia struct {
	ID               DiscussionMediaID
	ThreadRevisionID *DiscussionThreadRevisionID
	ReplyRevisionID  *DiscussionReplyRevisionID
	Position         int
	OwnerUserID      UserID
	ObjectKey        string
	Filename         string
	ContentType      string
	SizeBytes        int64
	SHA256           string
	CreatedAt        time.Time
}

type DiscussionMediaInput struct {
	ObjectKey   string
	Filename    string
	ContentType string
	SizeBytes   int64
	SHA256      string
}

type DiscussionMention struct {
	ID                DiscussionMentionID
	ThreadRevisionID  *DiscussionThreadRevisionID
	ReplyRevisionID   *DiscussionReplyRevisionID
	TargetUserID      UserID
	MentionedByUserID UserID
	CreatedAt         time.Time
}

type DiscussionReaction struct {
	ID           DiscussionReactionID
	EntityType   DiscussionEntityType
	EntityID     string
	CourseID     CourseID
	UserID       UserID
	ReactionType DiscussionReactionType
	Active       bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
	RemovedAt    *time.Time
}

type DiscussionEndorsement struct {
	ID               DiscussionEndorsementID
	ReplyID          DiscussionReplyID
	CourseID         CourseID
	EndorsedByUserID UserID
	EndorsedAt       time.Time
}

type DiscussionThreadDraft struct {
	Title          string
	Content        string
	Category       DiscussionCategory
	Media          []DiscussionMediaInput
	MentionUserIDs []UserID
}

type DiscussionReplyDraft struct {
	Content        string
	Media          []DiscussionMediaInput
	MentionUserIDs []UserID
}

func (value DiscussionCategory) valid() bool {
	return value == DiscussionCategoryLearning || value == DiscussionCategoryQuestion || value == DiscussionCategoryDebugging
}

func (value DiscussionReactionType) valid() bool {
	return value == DiscussionReactionLike || value == DiscussionReactionHelpful || value == DiscussionReactionInsightful || value == DiscussionReactionCelebrate
}

func validateDiscussionThreadDraft(value DiscussionThreadDraft, actor UserID) error {
	if !value.Category.valid() {
		return invalidField("discussion_category", "must be learning, question, or debugging")
	}
	if err := validateText("discussion_title", value.Title, true, maximumDiscussionTitle); err != nil {
		return err
	}
	if err := validateText("discussion_content", value.Content, true, maximumDiscussionContent); err != nil {
		return err
	}
	return validateDiscussionArtifacts(value.Media, value.MentionUserIDs, actor)
}

func validateDiscussionReplyDraft(value DiscussionReplyDraft, actor UserID) error {
	if err := validateText("discussion_content", value.Content, true, maximumDiscussionContent); err != nil {
		return err
	}
	return validateDiscussionArtifacts(value.Media, value.MentionUserIDs, actor)
}

func validateDiscussionArtifacts(media []DiscussionMediaInput, mentions []UserID, actor UserID) error {
	if len(media) > MaximumDiscussionMedia {
		return invalidField("discussion_media", "must not contain more than 5 files")
	}
	for _, item := range media {
		if err := validateDiscussionMediaInput(item, actor); err != nil {
			return err
		}
	}
	if len(mentions) > 20 {
		return invalidField("discussion_mentions", "must not contain more than 20 users")
	}
	seen := make(map[UserID]struct{}, len(mentions))
	for _, target := range mentions {
		if err := validateUserID("mentioned_user_id", target); err != nil {
			return err
		}
		if target == actor {
			return invalidField("mentioned_user_id", "must not mention the author")
		}
		if _, exists := seen[target]; exists {
			return invalidField("discussion_mentions", "must not contain duplicate users")
		}
		seen[target] = struct{}{}
	}
	return nil
}

func validateDiscussionMediaInput(value DiscussionMediaInput, actor UserID) error {
	if err := validateText("discussion_object_key", value.ObjectKey, true, maximumDiscussionObjectKey); err != nil {
		return err
	}
	prefix := "discussions/" + string(actor) + "/"
	if !strings.HasPrefix(value.ObjectKey, prefix) || strings.HasPrefix(value.ObjectKey, "/") || strings.Contains(value.ObjectKey, "\\") || path.Clean(value.ObjectKey) != value.ObjectKey {
		return invalidField("discussion_object_key", "must be an opaque object owned by the author")
	}
	if err := validateText("discussion_filename", value.Filename, true, maximumDiscussionFilename); err != nil {
		return err
	}
	if path.Base(value.Filename) != value.Filename || value.Filename == "." || value.Filename == ".." || strings.Contains(value.Filename, "\\") {
		return invalidField("discussion_filename", "must be a base filename")
	}
	if err := validateText("discussion_content_type", value.ContentType, true, maximumDiscussionContentType); err != nil {
		return err
	}
	if value.ContentType != strings.ToLower(value.ContentType) || !strings.Contains(value.ContentType, "/") {
		return invalidField("discussion_content_type", "must be a lowercase media type")
	}
	if value.SizeBytes < 1 || value.SizeBytes > MaximumDiscussionMediaBytes {
		return invalidField("discussion_media_size", "must be between 1 byte and 25 MiB")
	}
	if !discussionSHA256Pattern.MatchString(value.SHA256) {
		return invalidField("discussion_media_sha256", "must be a lowercase SHA-256 digest")
	}
	return nil
}

func validateDiscussionRemoval(reason string) error {
	return validateText("discussion_removal_reason", reason, true, maximumDiscussionRemoval)
}
