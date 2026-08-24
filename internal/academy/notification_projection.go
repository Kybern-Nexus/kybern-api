package academy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
)

var ErrInvalidNotificationEvent = errors.New("invalid academy notification event")

var NotificationEventTypes = []string{
	AcademyEnrollmentActivatedEventType,
	AcademyCourseInstructorAssignedEventType,
	AcademyCurriculumReviewedEventType,
	AcademyClassSessionScheduledEventType,
	AcademyClassSessionRescheduledEventType,
	AcademyClassSessionCancelledEventType,
	AcademySessionRecordingPublishedEventType,
	AcademyAssignmentCreatedEventType,
	AcademyAssignmentGradedEventType,
	AcademyLabPublishedEventType,
	AcademyLabReviewedEventType,
	AcademyLabWinnerEventType,
	AcademyDiscussionThreadCreatedEventType,
	AcademyDiscussionThreadUpdatedEventType,
	AcademyDiscussionReplyCreatedEventType,
	AcademyDiscussionReplyUpdatedEventType,
	AcademyDiscussionReactionSetEventType,
	AcademyDiscussionReplyEndorsedEventType,
	AcademyCapstoneReviewedEventType,
	AcademyGraduationApprovedEventType,
}

type NotificationProjectionHandler struct{ db database.DBTX }

func NewNotificationProjectionHandler(db database.DBTX) (*NotificationProjectionHandler, error) {
	if db == nil {
		return nil, ErrNotificationUnavailable
	}
	return &NotificationProjectionHandler{db: db}, nil
}

type notificationEventPayload struct {
	Operation                 string                          `json:"operation"`
	ActorID                   *UserID                         `json:"actorId,omitempty"`
	ApplicationID             *ApplicationID                  `json:"applicationId,omitempty"`
	EnrollmentID              *EnrollmentID                   `json:"enrollmentId,omitempty"`
	BillingEventID            *BillingEventID                 `json:"billingEventId,omitempty"`
	CohortID                  *CohortID                       `json:"cohortId,omitempty"`
	CourseID                  *CourseID                       `json:"courseId,omitempty"`
	UserID                    *UserID                         `json:"userId,omitempty"`
	AssignmentID              *CourseInstructorAssignmentID   `json:"assignmentId,omitempty"`
	PreviousAssignmentID      *CourseInstructorAssignmentID   `json:"previousAssignmentId,omitempty"`
	InstructorUserID          *UserID                         `json:"instructorUserId,omitempty"`
	CurriculumVersionID       *CurriculumVersionID            `json:"curriculumVersionId,omitempty"`
	SourceCurriculumVersionID *CurriculumVersionID            `json:"sourceCurriculumVersionId,omitempty"`
	CurriculumReviewID        *CurriculumReviewID             `json:"curriculumReviewId,omitempty"`
	Status                    string                          `json:"status,omitempty"`
	Role                      string                          `json:"role,omitempty"`
	Decision                  string                          `json:"decision,omitempty"`
	WeekCount                 int                             `json:"weekCount,omitempty"`
	MaterialCount             int                             `json:"materialCount,omitempty"`
	ClassSessionID            *ClassSessionID                 `json:"classSessionId,omitempty"`
	CurriculumWeekID          *CurriculumWeekID               `json:"curriculumWeekId,omitempty"`
	SessionRecordingID        *SessionRecordingID             `json:"sessionRecordingId,omitempty"`
	AttendanceRecordID        *AttendanceRecordID             `json:"attendanceRecordId,omitempty"`
	AcademyAssignmentID       *AssignmentID                   `json:"academyAssignmentId,omitempty"`
	AssignmentSubmissionID    *AssignmentSubmissionID         `json:"assignmentSubmissionId,omitempty"`
	AssignmentRevisionID      *AssignmentSubmissionRevisionID `json:"assignmentRevisionId,omitempty"`
	AssignmentGradeID         *AssignmentGradeID              `json:"assignmentGradeId,omitempty"`
	RevisionNumber            int                             `json:"revisionNumber,omitempty"`
	Score                     *int                            `json:"score,omitempty"`
	BreakItLabID              *BreakItLabID                   `json:"labId,omitempty"`
	LabSubmissionID           *LabSubmissionID                `json:"labSubmissionId,omitempty"`
	LabRevisionID             *LabSubmissionRevisionID        `json:"labRevisionId,omitempty"`
	LabReviewID               *LabSubmissionReviewID          `json:"labReviewId,omitempty"`
	LabWinnerID               *LabWinnerID                    `json:"labWinnerId,omitempty"`
	DiscussionThreadID        *DiscussionThreadID             `json:"discussionThreadId,omitempty"`
	DiscussionReplyID         *DiscussionReplyID              `json:"discussionReplyId,omitempty"`
	DiscussionReactionID      *DiscussionReactionID           `json:"discussionReactionId,omitempty"`
	DiscussionEndorsementID   *DiscussionEndorsementID        `json:"discussionEndorsementId,omitempty"`
	CapstoneID                *CapstoneID                     `json:"capstoneId,omitempty"`
	CapstoneRevisionID        *CapstoneRevisionID             `json:"capstoneRevisionId,omitempty"`
	CapstoneReviewID          *CapstoneReviewID               `json:"capstoneReviewId,omitempty"`
	GraduationID              *GraduationID                   `json:"graduationId,omitempty"`
	AlumniProfileID           *AlumniProfileID                `json:"alumniProfileId,omitempty"`
}

type notificationProjection struct {
	category      NotificationCategory
	kind          NotificationKind
	subjectType   NotificationSubjectType
	subjectID     string
	courseID      *CourseID
	recipientSQL  string
	recipientArgs []any
}

func (handler *NotificationProjectionHandler) Handle(ctx context.Context, event outbox.StoredEvent) error {
	if handler == nil || handler.db == nil {
		return ErrNotificationUnavailable
	}
	payload, err := decodeNotificationEvent(event)
	if err != nil {
		return err
	}
	projections, err := handler.projections(ctx, event, payload)
	if err != nil {
		return err
	}
	for _, projection := range projections {
		if err := handler.insert(ctx, event, payload.ActorID, projection); err != nil {
			return fmt.Errorf("project %s notification from event %s: %w", projection.kind, event.ID, err)
		}
	}
	return nil
}

func decodeNotificationEvent(event outbox.StoredEvent) (notificationEventPayload, error) {
	if uuid.Validate(event.ID) != nil || event.Version != 1 || event.Source != "kybern-api/academy" || event.OccurredAt.IsZero() {
		return notificationEventPayload{}, ErrInvalidNotificationEvent
	}
	found := false
	for _, eventType := range NotificationEventTypes {
		if event.Type == eventType {
			found = true
			break
		}
	}
	if !found {
		return notificationEventPayload{}, ErrInvalidNotificationEvent
	}
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	var payload notificationEventPayload
	if err := decoder.Decode(&payload); err != nil {
		return notificationEventPayload{}, fmt.Errorf("%w: payload: %v", ErrInvalidNotificationEvent, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return notificationEventPayload{}, ErrInvalidNotificationEvent
	}
	return payload, nil
}

func (handler *NotificationProjectionHandler) projections(ctx context.Context, event outbox.StoredEvent, p notificationEventPayload) ([]notificationProjection, error) {
	courseLearners := `SELECT enrollment.user_id FROM academy.enrollments enrollment WHERE enrollment.course_id=$10::uuid AND enrollment.status='active'`
	direct := func(user *UserID) string {
		if user == nil {
			return ""
		}
		return `SELECT $10::uuid`
	}
	projection := notificationProjection{courseID: p.CourseID}
	switch event.Type {
	case AcademyEnrollmentActivatedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCourseUpdates, "enrollment_activated", "enrollment", id(p.EnrollmentID)
		projection.recipientSQL, projection.recipientArgs = direct(p.UserID), []any{pointer(p.UserID)}
	case AcademyCourseInstructorAssignedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCourseUpdates, "instructor_assigned", "course", id(p.CourseID)
		projection.recipientSQL, projection.recipientArgs = direct(p.InstructorUserID), []any{pointer(p.InstructorUserID)}
	case AcademyCurriculumReviewedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCourseUpdates, "curriculum_reviewed", "curriculum_version", id(p.CurriculumVersionID)
		projection.recipientSQL = `SELECT created_by_user_id FROM academy.curriculum_versions WHERE id=$10::uuid`
		projection.recipientArgs = []any{pointer(p.CurriculumVersionID)}
	case AcademyClassSessionScheduledEventType, AcademyClassSessionRescheduledEventType, AcademyClassSessionCancelledEventType, AcademySessionRecordingPublishedEventType:
		projection.category, projection.subjectType, projection.subjectID = NotificationCategoryCourseUpdates, "session", id(p.ClassSessionID)
		kinds := map[string]NotificationKind{AcademyClassSessionScheduledEventType: "session_scheduled", AcademyClassSessionRescheduledEventType: "session_rescheduled", AcademyClassSessionCancelledEventType: "session_cancelled", AcademySessionRecordingPublishedEventType: "recording_published"}
		projection.kind = kinds[event.Type]
		projection.recipientSQL, projection.recipientArgs = courseLearners, []any{pointer(p.CourseID)}
	case AcademyAssignmentCreatedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCoursework, "assignment_created", "assignment", id(p.AcademyAssignmentID)
		projection.recipientSQL, projection.recipientArgs = courseLearners, []any{pointer(p.CourseID)}
	case AcademyAssignmentGradedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCoursework, "assignment_graded", "assignment_submission", id(p.AssignmentSubmissionID)
		projection.recipientSQL = `SELECT user_id FROM academy.assignment_submissions WHERE id=$10::uuid`
		projection.recipientArgs = []any{pointer(p.AssignmentSubmissionID)}
	case AcademyLabPublishedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCoursework, "lab_published", "lab", id(p.BreakItLabID)
		projection.recipientSQL, projection.recipientArgs = courseLearners, []any{pointer(p.CourseID)}
	case AcademyLabReviewedEventType, AcademyLabWinnerEventType:
		projection.category, projection.subjectType, projection.subjectID = NotificationCategoryCoursework, "lab_submission", id(p.LabSubmissionID)
		if event.Type == AcademyLabReviewedEventType {
			projection.kind = "lab_reviewed"
		} else {
			projection.kind = "lab_winner"
		}
		projection.recipientSQL = `SELECT user_id FROM academy.lab_submissions WHERE id=$10::uuid`
		projection.recipientArgs = []any{pointer(p.LabSubmissionID)}
	case AcademyDiscussionThreadCreatedEventType, AcademyDiscussionThreadUpdatedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryDiscussions, "discussion_mention", "discussion_thread", id(p.DiscussionThreadID)
		projection.recipientSQL = `SELECT mention.target_user_id FROM academy.discussion_mentions mention JOIN academy.discussion_thread_revisions revision ON revision.id=mention.thread_revision_id WHERE revision.thread_id=$10::uuid AND revision.created_at=$11`
		projection.recipientArgs = []any{pointer(p.DiscussionThreadID), event.OccurredAt}
	case AcademyDiscussionReplyCreatedEventType, AcademyDiscussionReplyUpdatedEventType:
		mention := notificationProjection{category: NotificationCategoryDiscussions, kind: "discussion_mention", subjectType: "discussion_thread", subjectID: id(p.DiscussionThreadID), courseID: p.CourseID, recipientSQL: `SELECT mention.target_user_id FROM academy.discussion_mentions mention JOIN academy.discussion_reply_revisions revision ON revision.id=mention.reply_revision_id WHERE revision.reply_id=$10::uuid AND revision.created_at=$11`, recipientArgs: []any{pointer(p.DiscussionReplyID), event.OccurredAt}}
		if event.Type == AcademyDiscussionReplyUpdatedEventType {
			return []notificationProjection{mention}, nil
		}
		reply := notificationProjection{category: NotificationCategoryDiscussions, kind: "discussion_reply", subjectType: "discussion_thread", subjectID: id(p.DiscussionThreadID), courseID: p.CourseID, recipientSQL: `SELECT thread.author_user_id FROM academy.discussion_threads thread WHERE thread.id=$10::uuid AND NOT EXISTS (SELECT 1 FROM academy.discussion_mentions mention JOIN academy.discussion_reply_revisions revision ON revision.id=mention.reply_revision_id WHERE revision.reply_id=$11::uuid AND revision.created_at=$12 AND mention.target_user_id=thread.author_user_id)`, recipientArgs: []any{pointer(p.DiscussionThreadID), pointer(p.DiscussionReplyID), event.OccurredAt}}
		return []notificationProjection{mention, reply}, nil
	case AcademyDiscussionReactionSetEventType:
		projection.category, projection.kind, projection.subjectType = NotificationCategoryDiscussions, "discussion_reaction", "discussion_thread"
		projection.recipientSQL = `SELECT CASE reaction.entity_type WHEN 'thread' THEN thread.author_user_id ELSE reply.author_user_id END FROM academy.discussion_reactions reaction LEFT JOIN academy.discussion_threads thread ON reaction.entity_type='thread' AND thread.id=reaction.entity_id LEFT JOIN academy.discussion_replies reply ON reaction.entity_type='reply' AND reply.id=reaction.entity_id WHERE reaction.id=$10::uuid AND reaction.active`
		projection.recipientArgs = []any{pointer(p.DiscussionReactionID)}
		if p.DiscussionThreadID != nil {
			projection.subjectID = id(p.DiscussionThreadID)
		} else if p.DiscussionReplyID != nil {
			if err := handler.db.QueryRow(ctx, `SELECT thread_id::text FROM academy.discussion_replies WHERE id=$1::uuid`, *p.DiscussionReplyID).Scan(&projection.subjectID); err != nil {
				return nil, mapAcademyReadError("resolve reaction parent discussion thread", err)
			}
		} else {
			return nil, ErrInvalidNotificationEvent
		}
	case AcademyDiscussionReplyEndorsedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryDiscussions, "discussion_endorsement", "discussion_thread", id(p.DiscussionThreadID)
		projection.recipientSQL = `SELECT reply.author_user_id FROM academy.discussion_replies reply WHERE reply.id=$10::uuid`
		projection.recipientArgs = []any{pointer(p.DiscussionReplyID)}
	case AcademyCapstoneReviewedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCoursework, "capstone_reviewed", "capstone", id(p.CapstoneID)
		projection.recipientSQL = `SELECT user_id FROM academy.capstones WHERE id=$10::uuid`
		projection.recipientArgs = []any{pointer(p.CapstoneID)}
	case AcademyGraduationApprovedEventType:
		projection.category, projection.kind, projection.subjectType, projection.subjectID = NotificationCategoryCoursework, "graduation_approved", "graduation", id(p.GraduationID)
		projection.recipientSQL, projection.recipientArgs = direct(p.UserID), []any{pointer(p.UserID)}
	default:
		return nil, ErrInvalidNotificationEvent
	}
	if projection.subjectID == "" || projection.recipientSQL == "" {
		return nil, ErrInvalidNotificationEvent
	}
	return []notificationProjection{projection}, nil
}

func (handler *NotificationProjectionHandler) insert(ctx context.Context, event outbox.StoredEvent, actor *UserID, p notificationProjection) error {
	args := []any{event.ID, pointer(actor), p.category, p.kind, pointer(p.courseID), p.subjectType, p.subjectID, event.OccurredAt.UTC(), event.OccurredAt.UTC().Add(NotificationRetention)}
	args = append(args, p.recipientArgs...)
	_, err := handler.db.Exec(ctx, `WITH recipients(user_id) AS (`+p.recipientSQL+`) INSERT INTO academy.notifications (source_event_id,recipient_user_id,actor_user_id,category,kind,course_id,subject_type,subject_id,created_at,expires_at) SELECT $1::uuid,recipient.user_id,$2::uuid,$3,$4,$5::uuid,$6,$7::uuid,$8,$9 FROM recipients recipient LEFT JOIN academy.notification_preferences preference ON preference.user_id=recipient.user_id WHERE recipient.user_id IS NOT NULL AND recipient.user_id IS DISTINCT FROM $2::uuid AND COALESCE(CASE $3 WHEN 'course_updates' THEN preference.course_updates_in_app WHEN 'coursework' THEN preference.coursework_in_app WHEN 'discussions' THEN preference.discussions_in_app END,TRUE) ON CONFLICT (source_event_id,recipient_user_id,kind,subject_id) DO NOTHING`, args...)
	return mapAcademyReadError("insert projected notification", err)
}

func id[T ~string](value *T) string {
	if value == nil {
		return ""
	}
	return string(*value)
}
func pointer[T ~string](value *T) any {
	if value == nil {
		return nil
	}
	return string(*value)
}
