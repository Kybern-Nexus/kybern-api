package academy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const PermissionDiscussionModerate = "academy.discussion.moderate"

var (
	ErrDiscussionNotFound    = errors.New("academy discussion not found")
	ErrDiscussionForbidden   = errors.New("academy discussion operation is forbidden")
	ErrDiscussionConflict    = errors.New("academy discussion conflicts with current state")
	ErrDiscussionUnavailable = errors.New("academy discussion service is unavailable")
)

type DiscussionAccess struct {
	Manager           bool
	RequireAssignment bool
	EnrollmentID      *EnrollmentID
	CanWrite          bool
}

type DiscussionPage struct {
	Items                []DiscussionThread
	Total, Limit, Offset int
}

type DiscussionDetail struct {
	Thread  DiscussionThread
	Replies []DiscussionReply
}

type DiscussionStore interface {
	FindCourse(context.Context, CourseID) (Course, error)
	FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error)
	FindDiscussionEnrollment(context.Context, UserID, CourseID) (Enrollment, error)
	FindDiscussionThread(context.Context, DiscussionThreadID, UserID) (DiscussionThread, error)
	FindDiscussionReply(context.Context, DiscussionReplyID, UserID) (DiscussionReply, error)
	ListDiscussionThreads(context.Context, CourseID, UserID, DiscussionCategory, string, int, int) ([]DiscussionThread, int, error)
	ListDiscussionReplies(context.Context, DiscussionThreadID, UserID, int, int) ([]DiscussionReply, int, error)
	CreateDiscussionThread(context.Context, DiscussionThreadID, DiscussionThreadRevisionID, []DiscussionMediaID, []DiscussionMentionID, CourseID, UserID, DiscussionThreadDraft, time.Time, DiscussionAccess) (DiscussionThread, error)
	UpdateDiscussionThread(context.Context, DiscussionThreadID, DiscussionThreadRevisionID, []DiscussionMediaID, []DiscussionMentionID, UserID, DiscussionThreadDraft, time.Time, time.Time, DiscussionAccess) (DiscussionThread, error)
	ResolveDiscussionThread(context.Context, DiscussionThreadID, UserID, time.Time, time.Time, DiscussionAccess) (DiscussionThread, error)
	RemoveDiscussionThread(context.Context, DiscussionThreadID, UserID, string, time.Time, time.Time, DiscussionAccess) (DiscussionThread, error)
	CreateDiscussionReply(context.Context, DiscussionReplyID, DiscussionReplyRevisionID, []DiscussionMediaID, []DiscussionMentionID, DiscussionThreadID, UserID, DiscussionReplyDraft, time.Time, DiscussionAccess) (DiscussionReply, error)
	UpdateDiscussionReply(context.Context, DiscussionReplyID, DiscussionReplyRevisionID, []DiscussionMediaID, []DiscussionMentionID, UserID, DiscussionReplyDraft, time.Time, time.Time, DiscussionAccess) (DiscussionReply, error)
	RemoveDiscussionReply(context.Context, DiscussionReplyID, UserID, string, time.Time, time.Time, DiscussionAccess) (DiscussionReply, error)
	SetDiscussionReaction(context.Context, DiscussionReactionID, DiscussionEntityType, string, UserID, DiscussionReactionType, time.Time, DiscussionAccess) (DiscussionReaction, bool, error)
	RemoveDiscussionReaction(context.Context, DiscussionEntityType, string, UserID, DiscussionReactionType, time.Time, DiscussionAccess) (DiscussionReaction, bool, error)
	EndorseDiscussionReply(context.Context, DiscussionEndorsementID, DiscussionReplyID, UserID, time.Time, DiscussionAccess) (DiscussionEndorsement, error)
}

type DiscussionService struct {
	store      DiscussionStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

type CreateDiscussionThreadInput struct {
	ActorID  UserID
	CourseID CourseID
	Draft    DiscussionThreadDraft
}

type UpdateDiscussionThreadInput struct {
	ActorID           UserID
	ThreadID          DiscussionThreadID
	ExpectedUpdatedAt time.Time
	Draft             DiscussionThreadDraft
}

type DiscussionThreadMutationInput struct {
	ActorID           UserID
	ThreadID          DiscussionThreadID
	ExpectedUpdatedAt time.Time
	Reason            string
}

type CreateDiscussionReplyInput struct {
	ActorID  UserID
	ThreadID DiscussionThreadID
	Draft    DiscussionReplyDraft
}

type UpdateDiscussionReplyInput struct {
	ActorID           UserID
	ReplyID           DiscussionReplyID
	ExpectedUpdatedAt time.Time
	Draft             DiscussionReplyDraft
}

type RemoveDiscussionReplyInput struct {
	ActorID           UserID
	ReplyID           DiscussionReplyID
	ExpectedUpdatedAt time.Time
	Reason            string
}

type DiscussionReactionInput struct {
	ActorID      UserID
	EntityType   DiscussionEntityType
	EntityID     string
	ReactionType DiscussionReactionType
}

type EndorseDiscussionReplyInput struct {
	ActorID UserID
	ReplyID DiscussionReplyID
}

func NewDiscussionService(store DiscussionStore, authorizer AdministrationAuthorizer, ids AcademyIDGenerator, clock AdministrationClock) (*DiscussionService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrDiscussionUnavailable
	}
	return &DiscussionService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *DiscussionService) CreateThread(ctx context.Context, input CreateDiscussionThreadInput) (DiscussionThread, error) {
	now, err := service.now()
	if err != nil {
		return DiscussionThread{}, err
	}
	if err = validateCourseID(input.CourseID); err != nil {
		return DiscussionThread{}, err
	}
	if err = validateDiscussionThreadDraft(input.Draft, input.ActorID); err != nil {
		return DiscussionThread{}, err
	}
	access, err := service.authorize(ctx, input.ActorID, input.CourseID, now, true)
	if err != nil {
		return DiscussionThread{}, err
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return DiscussionThread{}, service.storeFailure("find discussion course", err)
	}
	if course.Status != CourseStatusPublished {
		return DiscussionThread{}, ErrDiscussionConflict
	}
	threadID, err := service.newThreadID()
	if err != nil {
		return DiscussionThread{}, err
	}
	revisionID, mediaIDs, mentionIDs, err := service.newThreadArtifacts(input.Draft)
	if err != nil {
		return DiscussionThread{}, err
	}
	value, err := service.store.CreateDiscussionThread(ctx, threadID, revisionID, mediaIDs, mentionIDs, input.CourseID, input.ActorID, input.Draft, now, access)
	if err != nil {
		return DiscussionThread{}, service.storeFailure("create discussion thread", err)
	}
	return value, nil
}

func (service *DiscussionService) UpdateThread(ctx context.Context, input UpdateDiscussionThreadInput) (DiscussionThread, error) {
	now, err := service.now()
	if err != nil {
		return DiscussionThread{}, err
	}
	if err = validateDiscussionThreadDraft(input.Draft, input.ActorID); err != nil {
		return DiscussionThread{}, err
	}
	current, err := service.store.FindDiscussionThread(ctx, input.ThreadID, input.ActorID)
	if err != nil {
		return DiscussionThread{}, service.storeFailure("find discussion thread", err)
	}
	access, err := service.authorize(ctx, input.ActorID, current.CourseID, now, true)
	if err != nil {
		return DiscussionThread{}, err
	}
	if current.AuthorUserID != input.ActorID || current.Status == DiscussionStatusRemoved || !current.UpdatedAt.Equal(input.ExpectedUpdatedAt.UTC()) || current.RevisionCount >= MaximumDiscussionRevisions {
		return DiscussionThread{}, ErrDiscussionConflict
	}
	revisionID, mediaIDs, mentionIDs, err := service.newThreadArtifacts(input.Draft)
	if err != nil {
		return DiscussionThread{}, err
	}
	value, err := service.store.UpdateDiscussionThread(ctx, input.ThreadID, revisionID, mediaIDs, mentionIDs, input.ActorID, input.Draft, input.ExpectedUpdatedAt.UTC(), now, access)
	if err != nil {
		return DiscussionThread{}, service.storeFailure("update discussion thread", err)
	}
	return value, nil
}

func (service *DiscussionService) ResolveThread(ctx context.Context, input DiscussionThreadMutationInput) (DiscussionThread, error) {
	return service.changeThreadState(ctx, input, false)
}

func (service *DiscussionService) RemoveThread(ctx context.Context, input DiscussionThreadMutationInput) (DiscussionThread, error) {
	if err := validateDiscussionRemoval(input.Reason); err != nil {
		return DiscussionThread{}, err
	}
	return service.changeThreadState(ctx, input, true)
}

func (service *DiscussionService) changeThreadState(ctx context.Context, input DiscussionThreadMutationInput, remove bool) (DiscussionThread, error) {
	now, err := service.now()
	if err != nil {
		return DiscussionThread{}, err
	}
	current, err := service.store.FindDiscussionThread(ctx, input.ThreadID, input.ActorID)
	if err != nil {
		return DiscussionThread{}, service.storeFailure("find discussion thread", err)
	}
	access, err := service.authorize(ctx, input.ActorID, current.CourseID, now, true)
	if err != nil {
		return DiscussionThread{}, err
	}
	if !access.Manager && current.AuthorUserID != input.ActorID {
		return DiscussionThread{}, ErrDiscussionForbidden
	}
	if current.Status == DiscussionStatusRemoved || !current.UpdatedAt.Equal(input.ExpectedUpdatedAt.UTC()) {
		return DiscussionThread{}, ErrDiscussionConflict
	}
	var value DiscussionThread
	if remove {
		value, err = service.store.RemoveDiscussionThread(ctx, input.ThreadID, input.ActorID, input.Reason, input.ExpectedUpdatedAt.UTC(), now, access)
	} else {
		if current.Status != DiscussionStatusOpen {
			return DiscussionThread{}, ErrDiscussionConflict
		}
		value, err = service.store.ResolveDiscussionThread(ctx, input.ThreadID, input.ActorID, input.ExpectedUpdatedAt.UTC(), now, access)
	}
	if err != nil {
		return DiscussionThread{}, service.storeFailure("change discussion thread state", err)
	}
	return value, nil
}

func (service *DiscussionService) ListThreads(ctx context.Context, actor UserID, course CourseID, category DiscussionCategory, search string, limit, offset int) (DiscussionPage, error) {
	if err := validateList(limit, offset); err != nil {
		return DiscussionPage{}, err
	}
	if category != "" && !category.valid() {
		return DiscussionPage{}, invalidField("discussion_category", "is invalid")
	}
	search = strings.TrimSpace(search)
	if len(search) > 200 {
		return DiscussionPage{}, invalidField("discussion_search", "must not exceed 200 characters")
	}
	now, err := service.now()
	if err != nil {
		return DiscussionPage{}, err
	}
	if _, err = service.authorize(ctx, actor, course, now, false); err != nil {
		return DiscussionPage{}, err
	}
	items, total, err := service.store.ListDiscussionThreads(ctx, course, actor, category, search, limit, offset)
	if err != nil {
		return DiscussionPage{}, service.storeFailure("list discussion threads", err)
	}
	return DiscussionPage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *DiscussionService) GetThread(ctx context.Context, actor UserID, id DiscussionThreadID, limit, offset int) (DiscussionDetail, int, error) {
	if err := validateList(limit, offset); err != nil {
		return DiscussionDetail{}, 0, err
	}
	now, err := service.now()
	if err != nil {
		return DiscussionDetail{}, 0, err
	}
	thread, err := service.store.FindDiscussionThread(ctx, id, actor)
	if err != nil {
		return DiscussionDetail{}, 0, service.storeFailure("find discussion thread", err)
	}
	if _, err = service.authorize(ctx, actor, thread.CourseID, now, false); err != nil {
		return DiscussionDetail{}, 0, err
	}
	replies, total, err := service.store.ListDiscussionReplies(ctx, id, actor, limit, offset)
	if err != nil {
		return DiscussionDetail{}, 0, service.storeFailure("list discussion replies", err)
	}
	return DiscussionDetail{Thread: thread, Replies: replies}, total, nil
}

func (service *DiscussionService) CreateReply(ctx context.Context, input CreateDiscussionReplyInput) (DiscussionReply, error) {
	now, err := service.now()
	if err != nil {
		return DiscussionReply{}, err
	}
	if err = validateDiscussionReplyDraft(input.Draft, input.ActorID); err != nil {
		return DiscussionReply{}, err
	}
	thread, err := service.store.FindDiscussionThread(ctx, input.ThreadID, input.ActorID)
	if err != nil {
		return DiscussionReply{}, service.storeFailure("find discussion thread", err)
	}
	access, err := service.authorize(ctx, input.ActorID, thread.CourseID, now, true)
	if err != nil {
		return DiscussionReply{}, err
	}
	if thread.Status != DiscussionStatusOpen {
		return DiscussionReply{}, ErrDiscussionConflict
	}
	replyID, revisionID, mediaIDs, mentionIDs, err := service.newReplyArtifacts(input.Draft)
	if err != nil {
		return DiscussionReply{}, err
	}
	value, err := service.store.CreateDiscussionReply(ctx, replyID, revisionID, mediaIDs, mentionIDs, input.ThreadID, input.ActorID, input.Draft, now, access)
	if err != nil {
		return DiscussionReply{}, service.storeFailure("create discussion reply", err)
	}
	return value, nil
}

func (service *DiscussionService) UpdateReply(ctx context.Context, input UpdateDiscussionReplyInput) (DiscussionReply, error) {
	now, err := service.now()
	if err != nil {
		return DiscussionReply{}, err
	}
	if err = validateDiscussionReplyDraft(input.Draft, input.ActorID); err != nil {
		return DiscussionReply{}, err
	}
	current, err := service.store.FindDiscussionReply(ctx, input.ReplyID, input.ActorID)
	if err != nil {
		return DiscussionReply{}, service.storeFailure("find discussion reply", err)
	}
	access, err := service.authorize(ctx, input.ActorID, current.CourseID, now, true)
	if err != nil {
		return DiscussionReply{}, err
	}
	if current.AuthorUserID != input.ActorID || current.Status == DiscussionStatusRemoved || !current.UpdatedAt.Equal(input.ExpectedUpdatedAt.UTC()) || current.RevisionCount >= MaximumDiscussionRevisions {
		return DiscussionReply{}, ErrDiscussionConflict
	}
	revisionID, mediaIDs, mentionIDs, err := service.newReplyRevisionArtifacts(input.Draft)
	if err != nil {
		return DiscussionReply{}, err
	}
	value, err := service.store.UpdateDiscussionReply(ctx, input.ReplyID, revisionID, mediaIDs, mentionIDs, input.ActorID, input.Draft, input.ExpectedUpdatedAt.UTC(), now, access)
	if err != nil {
		return DiscussionReply{}, service.storeFailure("update discussion reply", err)
	}
	return value, nil
}

func (service *DiscussionService) RemoveReply(ctx context.Context, input RemoveDiscussionReplyInput) (DiscussionReply, error) {
	if err := validateDiscussionRemoval(input.Reason); err != nil {
		return DiscussionReply{}, err
	}
	now, err := service.now()
	if err != nil {
		return DiscussionReply{}, err
	}
	current, err := service.store.FindDiscussionReply(ctx, input.ReplyID, input.ActorID)
	if err != nil {
		return DiscussionReply{}, service.storeFailure("find discussion reply", err)
	}
	access, err := service.authorize(ctx, input.ActorID, current.CourseID, now, true)
	if err != nil {
		return DiscussionReply{}, err
	}
	if !access.Manager && current.AuthorUserID != input.ActorID {
		return DiscussionReply{}, ErrDiscussionForbidden
	}
	if current.Status == DiscussionStatusRemoved || !current.UpdatedAt.Equal(input.ExpectedUpdatedAt.UTC()) {
		return DiscussionReply{}, ErrDiscussionConflict
	}
	value, err := service.store.RemoveDiscussionReply(ctx, input.ReplyID, input.ActorID, input.Reason, input.ExpectedUpdatedAt.UTC(), now, access)
	if err != nil {
		return DiscussionReply{}, service.storeFailure("remove discussion reply", err)
	}
	return value, nil
}

func (service *DiscussionService) SetReaction(ctx context.Context, input DiscussionReactionInput) (DiscussionReaction, bool, error) {
	return service.changeReaction(ctx, input, true)
}

func (service *DiscussionService) RemoveReaction(ctx context.Context, input DiscussionReactionInput) (DiscussionReaction, bool, error) {
	return service.changeReaction(ctx, input, false)
}

func (service *DiscussionService) changeReaction(ctx context.Context, input DiscussionReactionInput, active bool) (DiscussionReaction, bool, error) {
	now, err := service.now()
	if err != nil {
		return DiscussionReaction{}, false, err
	}
	if !input.ReactionType.valid() || (input.EntityType != DiscussionEntityThread && input.EntityType != DiscussionEntityReply) {
		return DiscussionReaction{}, false, invalidField("discussion_reaction", "is invalid")
	}
	var course CourseID
	if input.EntityType == DiscussionEntityThread {
		thread, findErr := service.store.FindDiscussionThread(ctx, DiscussionThreadID(input.EntityID), input.ActorID)
		if findErr != nil {
			return DiscussionReaction{}, false, service.storeFailure("find reaction thread", findErr)
		}
		course = thread.CourseID
		if thread.Status == DiscussionStatusRemoved {
			return DiscussionReaction{}, false, ErrDiscussionConflict
		}
	} else {
		reply, findErr := service.store.FindDiscussionReply(ctx, DiscussionReplyID(input.EntityID), input.ActorID)
		if findErr != nil {
			return DiscussionReaction{}, false, service.storeFailure("find reaction reply", findErr)
		}
		course = reply.CourseID
		if reply.Status == DiscussionStatusRemoved {
			return DiscussionReaction{}, false, ErrDiscussionConflict
		}
	}
	access, err := service.authorize(ctx, input.ActorID, course, now, true)
	if err != nil {
		return DiscussionReaction{}, false, err
	}
	if active {
		id, idErr := service.newID("discussion reaction")
		if idErr != nil {
			return DiscussionReaction{}, false, idErr
		}
		value, changed, writeErr := service.store.SetDiscussionReaction(ctx, DiscussionReactionID(id), input.EntityType, input.EntityID, input.ActorID, input.ReactionType, now, access)
		if writeErr != nil {
			return DiscussionReaction{}, false, service.storeFailure("set discussion reaction", writeErr)
		}
		return value, changed, nil
	}
	value, changed, err := service.store.RemoveDiscussionReaction(ctx, input.EntityType, input.EntityID, input.ActorID, input.ReactionType, now, access)
	if err != nil {
		return DiscussionReaction{}, false, service.storeFailure("remove discussion reaction", err)
	}
	return value, changed, nil
}

func (service *DiscussionService) EndorseReply(ctx context.Context, input EndorseDiscussionReplyInput) (DiscussionEndorsement, error) {
	now, err := service.now()
	if err != nil {
		return DiscussionEndorsement{}, err
	}
	reply, err := service.store.FindDiscussionReply(ctx, input.ReplyID, input.ActorID)
	if err != nil {
		return DiscussionEndorsement{}, service.storeFailure("find discussion reply", err)
	}
	access, err := service.authorizeManager(ctx, input.ActorID, reply.CourseID, now)
	if err != nil {
		return DiscussionEndorsement{}, err
	}
	if reply.Status == DiscussionStatusRemoved || reply.Endorsement != nil {
		return DiscussionEndorsement{}, ErrDiscussionConflict
	}
	id, err := service.newID("discussion endorsement")
	if err != nil {
		return DiscussionEndorsement{}, err
	}
	value, err := service.store.EndorseDiscussionReply(ctx, DiscussionEndorsementID(id), input.ReplyID, input.ActorID, now, access)
	if err != nil {
		return DiscussionEndorsement{}, service.storeFailure("endorse discussion reply", err)
	}
	return value, nil
}

func (service *DiscussionService) authorize(ctx context.Context, actor UserID, course CourseID, at time.Time, write bool) (DiscussionAccess, error) {
	if err := validateUserID("actor_id", actor); err != nil {
		return DiscussionAccess{}, err
	}
	if err := validateCourseID(course); err != nil {
		return DiscussionAccess{}, err
	}
	if access, err := service.authorizeManager(ctx, actor, course, at); err == nil {
		access.CanWrite = true
		return access, nil
	} else if !errors.Is(err, ErrDiscussionForbidden) {
		return DiscussionAccess{}, err
	}
	enrollment, err := service.store.FindDiscussionEnrollment(ctx, actor, course)
	if err != nil {
		return DiscussionAccess{}, ErrDiscussionForbidden
	}
	if (enrollment.Status != EnrollmentStatusActive && enrollment.Status != EnrollmentStatusCompleted) ||
		(enrollment.Status == EnrollmentStatusActive && !enrollment.CanAccess()) {
		return DiscussionAccess{}, ErrDiscussionForbidden
	}
	access := DiscussionAccess{EnrollmentID: &enrollment.ID, CanWrite: enrollment.CanAccess()}
	if write && !access.CanWrite {
		return DiscussionAccess{}, ErrDiscussionForbidden
	}
	return access, nil
}

func (service *DiscussionService) authorizeManager(ctx context.Context, actor UserID, course CourseID, at time.Time) (DiscussionAccess, error) {
	admin, err := service.authorizer.HasPermission(ctx, actor, PermissionCourseAdminister)
	if err != nil {
		return DiscussionAccess{}, fmt.Errorf("%w: authorize discussion administrator: %v", ErrDiscussionUnavailable, err)
	}
	if admin {
		return DiscussionAccess{Manager: true, CanWrite: true}, nil
	}
	manager, err := service.authorizer.HasPermission(ctx, actor, PermissionDiscussionModerate)
	if err != nil {
		return DiscussionAccess{}, fmt.Errorf("%w: authorize discussion moderator: %v", ErrDiscussionUnavailable, err)
	}
	if !manager {
		return DiscussionAccess{}, ErrDiscussionForbidden
	}
	assignment, err := service.store.FindActiveInstructorAssignment(ctx, course, actor, at)
	if err != nil || !assignment.CanManage(course, actor, at) {
		return DiscussionAccess{}, ErrDiscussionForbidden
	}
	return DiscussionAccess{Manager: true, RequireAssignment: true, CanWrite: true}, nil
}

func (service *DiscussionService) newThreadID() (DiscussionThreadID, error) {
	id, err := service.newID("discussion thread")
	return DiscussionThreadID(id), err
}
func (service *DiscussionService) newThreadArtifacts(draft DiscussionThreadDraft) (DiscussionThreadRevisionID, []DiscussionMediaID, []DiscussionMentionID, error) {
	id, err := service.newID("discussion thread revision")
	if err != nil {
		return "", nil, nil, err
	}
	media, mentions, err := service.newArtifactIDs(len(draft.Media), len(draft.MentionUserIDs))
	return DiscussionThreadRevisionID(id), media, mentions, err
}
func (service *DiscussionService) newReplyArtifacts(draft DiscussionReplyDraft) (DiscussionReplyID, DiscussionReplyRevisionID, []DiscussionMediaID, []DiscussionMentionID, error) {
	reply, err := service.newID("discussion reply")
	if err != nil {
		return "", "", nil, nil, err
	}
	revision, media, mentions, err := service.newReplyRevisionArtifacts(draft)
	return DiscussionReplyID(reply), revision, media, mentions, err
}
func (service *DiscussionService) newReplyRevisionArtifacts(draft DiscussionReplyDraft) (DiscussionReplyRevisionID, []DiscussionMediaID, []DiscussionMentionID, error) {
	id, err := service.newID("discussion reply revision")
	if err != nil {
		return "", nil, nil, err
	}
	media, mentions, err := service.newArtifactIDs(len(draft.Media), len(draft.MentionUserIDs))
	return DiscussionReplyRevisionID(id), media, mentions, err
}
func (service *DiscussionService) newArtifactIDs(mediaCount, mentionCount int) ([]DiscussionMediaID, []DiscussionMentionID, error) {
	media := make([]DiscussionMediaID, mediaCount)
	mentions := make([]DiscussionMentionID, mentionCount)
	for i := range media {
		id, err := service.newID("discussion media")
		if err != nil {
			return nil, nil, err
		}
		media[i] = DiscussionMediaID(id)
	}
	for i := range mentions {
		id, err := service.newID("discussion mention")
		if err != nil {
			return nil, nil, err
		}
		mentions[i] = DiscussionMentionID(id)
	}
	return media, mentions, nil
}

func (service *DiscussionService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: %s", ErrAcademyIDGenerationFailed, label)
	}
	return id, nil
}
func (service *DiscussionService) now() (time.Time, error) {
	if service == nil || service.store == nil || service.authorizer == nil || service.ids == nil || service.clock == nil {
		return time.Time{}, ErrDiscussionUnavailable
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, ErrDiscussionUnavailable
	}
	return now, nil
}
func (service *DiscussionService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrDiscussionNotFound) || errors.Is(err, ErrDiscussionForbidden) || errors.Is(err, ErrDiscussionConflict) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrDiscussionUnavailable, operation, err)
}
