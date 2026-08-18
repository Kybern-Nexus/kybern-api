package academy

import "time"

const AttendanceEarlyJoinWindow = 15 * time.Minute

type AttendanceEvidenceStatus string

const (
	AttendanceEvidenceRecorded   AttendanceEvidenceStatus = "recorded"
	AttendanceEvidenceUnrecorded AttendanceEvidenceStatus = "unrecorded"
)

type AttendanceRecord struct {
	ID            AttendanceRecordID
	SessionID     ClassSessionID
	EnrollmentID  EnrollmentID
	CourseID      CourseID
	UserID        UserID
	FirstJoinedAt time.Time
	LastJoinedAt  time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

type AttendanceEntry struct {
	Record    AttendanceRecord
	FirstName string
	LastName  string
}

type AttendanceHistoryItem struct {
	Session  ClassSession
	Status   ClassSessionStatus
	Evidence AttendanceEvidenceStatus
	Record   *AttendanceRecord
}

type AttendanceHistory struct {
	Enrollment Enrollment
	Items      []AttendanceHistoryItem
	Total      int
	Limit      int
	Offset     int
}

type AttendancePage struct {
	Session ClassSession
	Items   []AttendanceEntry
	Total   int
	Limit   int
	Offset  int
}

type JoinClassSessionResult struct {
	Session    ClassSession
	Attendance AttendanceRecord
	MeetingURL string
	Recorded   bool
}

func NewAttendanceRecord(id AttendanceRecordID, session ClassSession, enrollment Enrollment, joinedAt time.Time) (AttendanceRecord, error) {
	joinedAt = joinedAt.UTC()
	record := AttendanceRecord{
		ID: id, SessionID: session.ID, EnrollmentID: enrollment.ID,
		CourseID: session.CourseID, UserID: enrollment.UserID,
		FirstJoinedAt: joinedAt, LastJoinedAt: joinedAt,
		CreatedAt: joinedAt, UpdatedAt: joinedAt,
	}
	if err := record.Validate(); err != nil {
		return AttendanceRecord{}, err
	}
	if err := validateAttendanceJoin(session, enrollment, joinedAt); err != nil {
		return AttendanceRecord{}, err
	}
	return record, nil
}

func (record AttendanceRecord) Validate() error {
	if err := validateAttendanceRecordID(record.ID); err != nil {
		return err
	}
	if err := validateClassSessionID(record.SessionID); err != nil {
		return err
	}
	if err := validateEnrollmentID(record.EnrollmentID); err != nil {
		return err
	}
	if err := validateCourseID(record.CourseID); err != nil {
		return err
	}
	if err := validateUserID("user_id", record.UserID); err != nil {
		return err
	}
	if record.FirstJoinedAt.IsZero() || record.LastJoinedAt.IsZero() || record.LastJoinedAt.Before(record.FirstJoinedAt) {
		return invalidField("attendance_join_timeline", "must contain ordered join times")
	}
	if !record.CreatedAt.Equal(record.FirstJoinedAt) || !record.UpdatedAt.Equal(record.LastJoinedAt) {
		return invalidField("attendance_record_timeline", "must preserve the first and latest join times")
	}
	return nil
}

func validateAttendanceJoin(session ClassSession, enrollment Enrollment, joinedAt time.Time) error {
	if err := session.Validate(); err != nil {
		return err
	}
	if err := enrollment.Validate(); err != nil {
		return err
	}
	if enrollment.Status != EnrollmentStatusActive || enrollment.ActivatedAt == nil || enrollment.CourseID != session.CourseID {
		return ErrAttendanceForbidden
	}
	joinedAt = joinedAt.UTC()
	if joinedAt.Before(*enrollment.ActivatedAt) || session.CancelledAt != nil ||
		joinedAt.Before(session.StartsAt.Add(-AttendanceEarlyJoinWindow)) || !joinedAt.Before(session.EndsAt) {
		return ErrAttendanceConflict
	}
	return nil
}
