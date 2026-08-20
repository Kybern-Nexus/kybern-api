package httpapi

import (
	"net/http"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

type discussionMediaRequest struct {
	ObjectKey   string `json:"objectKey"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
	SHA256      string `json:"sha256"`
}

func discussionMediaInputs(values []discussionMediaRequest) []academy.DiscussionMediaInput {
	result := make([]academy.DiscussionMediaInput, 0, len(values))
	for _, value := range values {
		result = append(result, academy.DiscussionMediaInput{ObjectKey: value.ObjectKey, Filename: value.Filename, ContentType: value.ContentType, SizeBytes: value.SizeBytes, SHA256: value.SHA256})
	}
	return result
}

func discussionMentionInputs(values []string) []academy.UserID {
	result := make([]academy.UserID, 0, len(values))
	for _, value := range values {
		result = append(result, academy.UserID(value))
	}
	return result
}

type discussionThreadRequest struct {
	Title            string                     `json:"title"`
	Content          string                     `json:"content"`
	Category         academy.DiscussionCategory `json:"category"`
	Media            []discussionMediaRequest   `json:"media"`
	MentionedUserIDs []string                   `json:"mentionedUserIds"`
}

func (request discussionThreadRequest) draft() academy.DiscussionThreadDraft {
	return academy.DiscussionThreadDraft{Title: request.Title, Content: request.Content, Category: request.Category, Media: discussionMediaInputs(request.Media), MentionUserIDs: discussionMentionInputs(request.MentionedUserIDs)}
}

func (api *AcademyAPI) createDiscussionThread(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request discussionThreadRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.discussions.CreateThread(r.Context(), academy.CreateDiscussionThreadInput{ActorID: actor, CourseID: academy.CourseID(r.PathValue("courseID")), Draft: request.draft()})
	if err != nil {
		api.writeError(w, r, "create_discussion_thread", err)
		return
	}
	api.logMutation(r, "create_discussion_thread", actor, "discussion_thread_id", value.ID)
	WriteSuccess(w, http.StatusCreated, discussionThreadResponse(value))
}

type updateDiscussionThreadRequest struct {
	discussionThreadRequest
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
}

func (api *AcademyAPI) updateDiscussionThread(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request updateDiscussionThreadRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.discussions.UpdateThread(r.Context(), academy.UpdateDiscussionThreadInput{ActorID: actor, ThreadID: academy.DiscussionThreadID(r.PathValue("threadID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Draft: request.discussionThreadRequest.draft()})
	if err != nil {
		api.writeError(w, r, "update_discussion_thread", err)
		return
	}
	api.logMutation(r, "update_discussion_thread", actor, "discussion_thread_id", value.ID)
	WriteSuccess(w, http.StatusOK, discussionThreadResponse(value))
}

func (api *AcademyAPI) listDiscussionThreads(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	page, err := api.discussions.ListThreads(r.Context(), actor, academy.CourseID(r.PathValue("courseID")), academy.DiscussionCategory(r.URL.Query().Get("category")), r.URL.Query().Get("search"), limit, offset)
	if err != nil {
		api.writeError(w, r, "list_discussion_threads", err)
		return
	}
	items := make([]any, 0, len(page.Items))
	for _, item := range page.Items {
		items = append(items, discussionThreadResponse(item))
	}
	WriteSuccessWithMeta(w, http.StatusOK, items, pageMeta(page.Total, page.Limit, page.Offset))
}

func (api *AcademyAPI) getDiscussionThread(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parsePage(w, r)
	if !ok {
		return
	}
	detail, total, err := api.discussions.GetThread(r.Context(), actor, academy.DiscussionThreadID(r.PathValue("threadID")), limit, offset)
	if err != nil {
		api.writeError(w, r, "get_discussion_thread", err)
		return
	}
	replies := make([]any, 0, len(detail.Replies))
	for _, reply := range detail.Replies {
		replies = append(replies, discussionReplyResponse(reply))
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"thread": discussionThreadResponse(detail.Thread), "replies": replies, "repliesMeta": pageMeta(total, limit, offset)})
}

type discussionMutationRequest struct {
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
	Reason            string    `json:"reason"`
}

func (api *AcademyAPI) resolveDiscussionThread(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request discussionMutationRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.discussions.ResolveThread(r.Context(), academy.DiscussionThreadMutationInput{ActorID: actor, ThreadID: academy.DiscussionThreadID(r.PathValue("threadID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt})
	if err != nil {
		api.writeError(w, r, "resolve_discussion_thread", err)
		return
	}
	api.logMutation(r, "resolve_discussion_thread", actor, "discussion_thread_id", value.ID)
	WriteSuccess(w, http.StatusOK, discussionThreadResponse(value))
}

func (api *AcademyAPI) removeDiscussionThread(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request discussionMutationRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.discussions.RemoveThread(r.Context(), academy.DiscussionThreadMutationInput{ActorID: actor, ThreadID: academy.DiscussionThreadID(r.PathValue("threadID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Reason: request.Reason})
	if err != nil {
		api.writeError(w, r, "remove_discussion_thread", err)
		return
	}
	api.logMutation(r, "remove_discussion_thread", actor, "discussion_thread_id", value.ID)
	WriteSuccess(w, http.StatusOK, discussionThreadResponse(value))
}

type discussionReplyRequest struct {
	Content          string                   `json:"content"`
	Media            []discussionMediaRequest `json:"media"`
	MentionedUserIDs []string                 `json:"mentionedUserIds"`
}

func (request discussionReplyRequest) draft() academy.DiscussionReplyDraft {
	return academy.DiscussionReplyDraft{Content: request.Content, Media: discussionMediaInputs(request.Media), MentionUserIDs: discussionMentionInputs(request.MentionedUserIDs)}
}

func (api *AcademyAPI) createDiscussionReply(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request discussionReplyRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.discussions.CreateReply(r.Context(), academy.CreateDiscussionReplyInput{ActorID: actor, ThreadID: academy.DiscussionThreadID(r.PathValue("threadID")), Draft: request.draft()})
	if err != nil {
		api.writeError(w, r, "create_discussion_reply", err)
		return
	}
	api.logMutation(r, "create_discussion_reply", actor, "discussion_reply_id", value.ID)
	WriteSuccess(w, http.StatusCreated, discussionReplyResponse(value))
}

type updateDiscussionReplyRequest struct {
	discussionReplyRequest
	ExpectedUpdatedAt time.Time `json:"expectedUpdatedAt"`
}

func (api *AcademyAPI) updateDiscussionReply(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request updateDiscussionReplyRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.discussions.UpdateReply(r.Context(), academy.UpdateDiscussionReplyInput{ActorID: actor, ReplyID: academy.DiscussionReplyID(r.PathValue("replyID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Draft: request.discussionReplyRequest.draft()})
	if err != nil {
		api.writeError(w, r, "update_discussion_reply", err)
		return
	}
	api.logMutation(r, "update_discussion_reply", actor, "discussion_reply_id", value.ID)
	WriteSuccess(w, http.StatusOK, discussionReplyResponse(value))
}

func (api *AcademyAPI) removeDiscussionReply(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	var request discussionMutationRequest
	if !decodeAcademyJSON(w, r, &request) {
		return
	}
	value, err := api.discussions.RemoveReply(r.Context(), academy.RemoveDiscussionReplyInput{ActorID: actor, ReplyID: academy.DiscussionReplyID(r.PathValue("replyID")), ExpectedUpdatedAt: request.ExpectedUpdatedAt, Reason: request.Reason})
	if err != nil {
		api.writeError(w, r, "remove_discussion_reply", err)
		return
	}
	api.logMutation(r, "remove_discussion_reply", actor, "discussion_reply_id", value.ID)
	WriteSuccess(w, http.StatusOK, discussionReplyResponse(value))
}

func discussionReactionInput(actor academy.UserID, r *http.Request) academy.DiscussionReactionInput {
	return academy.DiscussionReactionInput{ActorID: actor, EntityType: academy.DiscussionEntityType(r.PathValue("entityType")), EntityID: r.PathValue("entityID"), ReactionType: academy.DiscussionReactionType(r.PathValue("reactionType"))}
}

func (api *AcademyAPI) setDiscussionReaction(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, changed, err := api.discussions.SetReaction(r.Context(), discussionReactionInput(actor, r))
	if err != nil {
		api.writeError(w, r, "set_discussion_reaction", err)
		return
	}
	if changed {
		api.logMutation(r, "set_discussion_reaction", actor, "discussion_reaction_id", value.ID)
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"active": true, "changed": changed, "reaction": discussionReactionResponse(value)})
}

func (api *AcademyAPI) removeDiscussionReaction(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, changed, err := api.discussions.RemoveReaction(r.Context(), discussionReactionInput(actor, r))
	if err != nil {
		api.writeError(w, r, "remove_discussion_reaction", err)
		return
	}
	if changed {
		api.logMutation(r, "remove_discussion_reaction", actor, "discussion_reaction_id", value.ID)
	}
	WriteSuccess(w, http.StatusOK, map[string]any{"active": false, "changed": changed})
}

func (api *AcademyAPI) endorseDiscussionReply(w http.ResponseWriter, r *http.Request) {
	actor, ok := principalUser(w, r)
	if !ok {
		return
	}
	value, err := api.discussions.EndorseReply(r.Context(), academy.EndorseDiscussionReplyInput{ActorID: actor, ReplyID: academy.DiscussionReplyID(r.PathValue("replyID"))})
	if err != nil {
		api.writeError(w, r, "endorse_discussion_reply", err)
		return
	}
	api.logMutation(r, "endorse_discussion_reply", actor, "discussion_endorsement_id", value.ID)
	WriteSuccess(w, http.StatusCreated, discussionEndorsementResponse(value))
}

func discussionThreadResponse(value academy.DiscussionThread) map[string]any {
	result := map[string]any{"id": value.ID, "courseId": value.CourseID, "authorUserId": value.AuthorUserID, "category": value.Category, "status": value.Status, "currentRevisionId": value.CurrentRevisionID, "revisionCount": value.RevisionCount, "replyCount": value.ReplyCount, "reactionCounts": value.ReactionCounts, "viewerReactions": value.ViewerReactions, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt, "resolvedAt": value.ResolvedAt, "removedAt": value.RemovedAt}
	if value.Status != academy.DiscussionStatusRemoved {
		result["title"] = value.CurrentRevision.Title
		result["content"] = value.CurrentRevision.Content
		result["media"] = discussionMediaResponse(value.CurrentRevision.Media)
		result["mentionedUserIds"] = discussionMentionResponse(value.CurrentRevision.Mentions)
	}
	return result
}

func discussionReplyResponse(value academy.DiscussionReply) map[string]any {
	result := map[string]any{"id": value.ID, "threadId": value.ThreadID, "courseId": value.CourseID, "authorUserId": value.AuthorUserID, "status": value.Status, "currentRevisionId": value.CurrentRevisionID, "revisionCount": value.RevisionCount, "reactionCounts": value.ReactionCounts, "viewerReactions": value.ViewerReactions, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt, "removedAt": value.RemovedAt}
	if value.Status != academy.DiscussionStatusRemoved {
		result["content"] = value.CurrentRevision.Content
		result["media"] = discussionMediaResponse(value.CurrentRevision.Media)
		result["mentionedUserIds"] = discussionMentionResponse(value.CurrentRevision.Mentions)
	}
	if value.Endorsement != nil {
		result["endorsement"] = discussionEndorsementResponse(*value.Endorsement)
	}
	return result
}

func discussionMediaResponse(values []academy.DiscussionMedia) []any {
	result := make([]any, 0, len(values))
	for _, value := range values {
		result = append(result, map[string]any{"id": value.ID, "position": value.Position, "filename": value.Filename, "contentType": value.ContentType, "sizeBytes": value.SizeBytes, "sha256": value.SHA256, "createdAt": value.CreatedAt})
	}
	return result
}
func discussionMentionResponse(values []academy.DiscussionMention) []academy.UserID {
	result := make([]academy.UserID, 0, len(values))
	for _, value := range values {
		result = append(result, value.TargetUserID)
	}
	return result
}
func discussionReactionResponse(value academy.DiscussionReaction) map[string]any {
	return map[string]any{"id": value.ID, "entityType": value.EntityType, "entityId": value.EntityID, "reactionType": value.ReactionType, "active": value.Active, "createdAt": value.CreatedAt, "updatedAt": value.UpdatedAt}
}
func discussionEndorsementResponse(value academy.DiscussionEndorsement) map[string]any {
	return map[string]any{"id": value.ID, "replyId": value.ReplyID, "endorsedByUserId": value.EndorsedByUserID, "endorsedAt": value.EndorsedAt}
}
