package academy

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	MaximumAssignmentsPerWeek      = 20
	MaximumAssignmentFiles         = 10
	MaximumAssignmentRevisions     = 20
	MaximumAssignmentFileBytes     = 50 * 1024 * 1024
	maximumAssignmentTitle         = 200
	maximumAssignmentInstructions  = 20000
	maximumAssignmentComment       = 4000
	maximumAssignmentFeedback      = 4000
	maximumAssignmentRepositoryURL = 2048
	maximumAssignmentObjectKey     = 512
	maximumAssignmentFilename      = 255
	maximumAssignmentContentType   = 100
)

var assignmentSHA256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type AssignmentStatus string

const (
	AssignmentStatusScheduled AssignmentStatus = "scheduled"
	AssignmentStatusOpen      AssignmentStatus = "open"
	AssignmentStatusClosed    AssignmentStatus = "closed"
)

type Assignment struct {
	ID                  AssignmentID
	CourseID            CourseID
	CurriculumVersionID CurriculumVersionID
	CurriculumWeekID    CurriculumWeekID
	Position            int
	Title               string
	Instructions        string
	OpensAt             time.Time
	DueAt               time.Time
	MaximumScore        int
	PassingScore        int
	RepositoryRequired  bool
	FilesAllowed        bool
	MaximumFiles        int
	CreatedByUserID     UserID
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

type AssignmentDraft struct {
	Position           int
	Title              string
	Instructions       string
	OpensAt            time.Time
	DueAt              time.Time
	MaximumScore       int
	PassingScore       int
	RepositoryRequired bool
	FilesAllowed       bool
	MaximumFiles       int
}

func NewAssignment(
	id AssignmentID,
	course Course,
	week CurriculumWeek,
	draft AssignmentDraft,
	createdBy UserID,
	createdAt time.Time,
) (Assignment, error) {
	assignment := Assignment{
		ID: id, CourseID: course.ID, CurriculumVersionID: week.CurriculumVersionID,
		CurriculumWeekID: week.ID, Position: draft.Position, Title: draft.Title,
		Instructions: draft.Instructions, OpensAt: draft.OpensAt.UTC(), DueAt: draft.DueAt.UTC(),
		MaximumScore: draft.MaximumScore, PassingScore: draft.PassingScore,
		RepositoryRequired: draft.RepositoryRequired, FilesAllowed: draft.FilesAllowed,
		MaximumFiles: draft.MaximumFiles, CreatedByUserID: createdBy,
		CreatedAt: createdAt.UTC(), UpdatedAt: createdAt.UTC(),
	}
	if err := assignment.Validate(); err != nil {
		return Assignment{}, err
	}
	if err := course.Validate(); err != nil {
		return Assignment{}, err
	}
	if err := week.Validate(); err != nil {
		return Assignment{}, err
	}
	if course.Status != CourseStatusPublished || course.PublishedCurriculumVersionID == nil ||
		*course.PublishedCurriculumVersionID != week.CurriculumVersionID {
		return Assignment{}, ErrAssignmentConflict
	}
	return assignment, nil
}

func (assignment Assignment) Validate() error {
	if err := validateAssignmentID(assignment.ID); err != nil {
		return err
	}
	if err := validateCourseID(assignment.CourseID); err != nil {
		return err
	}
	if err := validateCurriculumVersionID(assignment.CurriculumVersionID); err != nil {
		return err
	}
	if err := validateCurriculumWeekID(assignment.CurriculumWeekID); err != nil {
		return err
	}
	if err := validateUserID("created_by_user_id", assignment.CreatedByUserID); err != nil {
		return err
	}
	if assignment.Position < 1 || assignment.Position > MaximumAssignmentsPerWeek {
		return invalidField("assignment_position", "must be between 1 and 20")
	}
	if err := validateText("assignment_title", assignment.Title, true, maximumAssignmentTitle); err != nil {
		return err
	}
	if err := validateText("assignment_instructions", assignment.Instructions, true, maximumAssignmentInstructions); err != nil {
		return err
	}
	if assignment.OpensAt.IsZero() || assignment.DueAt.IsZero() || !assignment.DueAt.After(assignment.OpensAt) {
		return invalidField("assignment_window", "must have a due time after its opening time")
	}
	if assignment.MaximumScore < 1 || assignment.MaximumScore > 1000 {
		return invalidField("maximum_score", "must be between 1 and 1000")
	}
	if assignment.PassingScore < 0 || assignment.PassingScore > assignment.MaximumScore {
		return invalidField("passing_score", "must be between zero and the maximum score")
	}
	if assignment.MaximumFiles < 0 || assignment.MaximumFiles > MaximumAssignmentFiles ||
		assignment.FilesAllowed != (assignment.MaximumFiles > 0) ||
		(!assignment.RepositoryRequired && !assignment.FilesAllowed) {
		return invalidField("assignment_file_policy", "must allow a repository, one to ten files, or both")
	}
	if err := validateTimeline(assignment.CreatedAt, assignment.UpdatedAt); err != nil {
		return err
	}
	if !assignment.UpdatedAt.Before(assignment.OpensAt) {
		return invalidField("updated_at", "must precede the assignment opening time")
	}
	return nil
}

func (assignment Assignment) Status(at time.Time) AssignmentStatus {
	at = at.UTC()
	if at.Before(assignment.OpensAt) {
		return AssignmentStatusScheduled
	}
	if at.Before(assignment.DueAt) {
		return AssignmentStatusOpen
	}
	return AssignmentStatusClosed
}

func (assignment Assignment) Update(draft AssignmentDraft, expectedUpdatedAt, at time.Time) (Assignment, error) {
	if err := assignment.Validate(); err != nil {
		return Assignment{}, err
	}
	at = at.UTC()
	if !assignment.UpdatedAt.Equal(expectedUpdatedAt.UTC()) || !at.Before(assignment.OpensAt) || !at.After(assignment.UpdatedAt) {
		return Assignment{}, ErrAssignmentConflict
	}
	if draft.Position != assignment.Position {
		return Assignment{}, ErrAssignmentConflict
	}
	assignment.Title, assignment.Instructions = draft.Title, draft.Instructions
	assignment.OpensAt, assignment.DueAt = draft.OpensAt.UTC(), draft.DueAt.UTC()
	assignment.MaximumScore, assignment.PassingScore = draft.MaximumScore, draft.PassingScore
	assignment.RepositoryRequired, assignment.FilesAllowed = draft.RepositoryRequired, draft.FilesAllowed
	assignment.MaximumFiles, assignment.UpdatedAt = draft.MaximumFiles, at
	if err := assignment.Validate(); err != nil {
		return Assignment{}, err
	}
	return assignment, nil
}

type AssignmentSubmissionStatus string

const (
	AssignmentSubmissionPending AssignmentSubmissionStatus = "pending"
	AssignmentSubmissionPassed  AssignmentSubmissionStatus = "passed"
	AssignmentSubmissionFailed  AssignmentSubmissionStatus = "failed"
)

func (status AssignmentSubmissionStatus) valid() bool {
	return status == AssignmentSubmissionPending || status == AssignmentSubmissionPassed || status == AssignmentSubmissionFailed
}

type AssignmentSubmission struct {
	ID                AssignmentSubmissionID
	AssignmentID      AssignmentID
	EnrollmentID      EnrollmentID
	CourseID          CourseID
	UserID            UserID
	CurrentRevisionID AssignmentSubmissionRevisionID
	CurrentGradeID    *AssignmentGradeID
	Status            AssignmentSubmissionStatus
	RevisionCount     int
	SubmittedAt       time.Time
	UpdatedAt         time.Time
	Revisions         []AssignmentSubmissionRevision
	Grades            []AssignmentGrade
}

type AssignmentSubmissionRevision struct {
	ID             AssignmentSubmissionRevisionID
	SubmissionID   AssignmentSubmissionID
	RevisionNumber int
	RepositoryURL  string
	Comment        string
	SubmittedAt    time.Time
	Files          []AssignmentSubmissionFile
}

type AssignmentSubmissionFile struct {
	ID          AssignmentSubmissionFileID
	RevisionID  AssignmentSubmissionRevisionID
	Position    int
	ObjectKey   string
	Filename    string
	ContentType string
	SizeBytes   int64
	SHA256      string
	CreatedAt   time.Time
}

type AssignmentFileDraft struct {
	ObjectKey   string
	Filename    string
	ContentType string
	SizeBytes   int64
	SHA256      string
}

type AssignmentGrade struct {
	ID                AssignmentGradeID
	SubmissionID      AssignmentSubmissionID
	RevisionID        AssignmentSubmissionRevisionID
	GraderUserID      UserID
	Score             int
	Outcome           AssignmentSubmissionStatus
	Feedback          string
	SupersedesGradeID *AssignmentGradeID
	GradedAt          time.Time
}

type AssignmentSubmissionEntry struct {
	Submission AssignmentSubmission
	FirstName  string
	LastName   string
}

type AssignmentPage struct {
	Items  []Assignment
	Total  int
	Limit  int
	Offset int
}

type AssignmentSubmissionPage struct {
	Items  []AssignmentSubmissionEntry
	Total  int
	Limit  int
	Offset int
}

func NewAssignmentSubmissionRevision(
	id AssignmentSubmissionRevisionID,
	submissionID AssignmentSubmissionID,
	revisionNumber int,
	repositoryURL string,
	comment string,
	fileIDs []AssignmentSubmissionFileID,
	files []AssignmentFileDraft,
	assignment Assignment,
	userID UserID,
	at time.Time,
) (AssignmentSubmissionRevision, error) {
	revision := AssignmentSubmissionRevision{
		ID: id, SubmissionID: submissionID, RevisionNumber: revisionNumber,
		RepositoryURL: repositoryURL, Comment: comment, SubmittedAt: at.UTC(),
		Files: make([]AssignmentSubmissionFile, 0, len(files)),
	}
	if len(fileIDs) != len(files) {
		return AssignmentSubmissionRevision{}, invalidField("assignment_files", "must have server-generated identifiers")
	}
	for index, draft := range files {
		file := AssignmentSubmissionFile{
			ID: fileIDs[index], RevisionID: id, Position: index + 1,
			ObjectKey: draft.ObjectKey, Filename: draft.Filename,
			ContentType: draft.ContentType, SizeBytes: draft.SizeBytes,
			SHA256: draft.SHA256, CreatedAt: at.UTC(),
		}
		if err := file.Validate(userID); err != nil {
			return AssignmentSubmissionRevision{}, err
		}
		revision.Files = append(revision.Files, file)
	}
	if err := revision.Validate(); err != nil {
		return AssignmentSubmissionRevision{}, err
	}
	if err := validateAssignmentArtifacts(assignment, revision); err != nil {
		return AssignmentSubmissionRevision{}, err
	}
	return revision, nil
}

func (submission AssignmentSubmission) Validate() error {
	if err := validateAssignmentSubmissionID(submission.ID); err != nil {
		return err
	}
	if err := validateAssignmentID(submission.AssignmentID); err != nil {
		return err
	}
	if err := validateEnrollmentID(submission.EnrollmentID); err != nil {
		return err
	}
	if err := validateCourseID(submission.CourseID); err != nil {
		return err
	}
	if err := validateUserID("user_id", submission.UserID); err != nil {
		return err
	}
	if err := validateAssignmentSubmissionRevisionID(submission.CurrentRevisionID); err != nil {
		return err
	}
	if submission.CurrentGradeID != nil {
		if err := validateAssignmentGradeID(*submission.CurrentGradeID); err != nil {
			return err
		}
	}
	if !submission.Status.valid() || submission.RevisionCount < 1 || submission.RevisionCount > MaximumAssignmentRevisions {
		return invalidField("assignment_submission_state", "is unsupported")
	}
	if submission.SubmittedAt.IsZero() || submission.UpdatedAt.Before(submission.SubmittedAt) {
		return invalidField("assignment_submission_timeline", "must contain ordered timestamps")
	}
	if submission.CurrentGradeID == nil && submission.Status != AssignmentSubmissionPending {
		return invalidField("assignment_submission_status", "must be pending without a grade")
	}
	return nil
}

func (revision AssignmentSubmissionRevision) Validate() error {
	if err := validateAssignmentSubmissionRevisionID(revision.ID); err != nil {
		return err
	}
	if err := validateAssignmentSubmissionID(revision.SubmissionID); err != nil {
		return err
	}
	if revision.RevisionNumber < 1 || revision.RevisionNumber > MaximumAssignmentRevisions {
		return invalidField("assignment_revision_number", "must be between 1 and 20")
	}
	if err := validateAssignmentRepositoryURL(revision.RepositoryURL); err != nil {
		return err
	}
	if err := validateText("assignment_comment", revision.Comment, false, maximumAssignmentComment); err != nil {
		return err
	}
	if revision.SubmittedAt.IsZero() {
		return invalidField("submitted_at", "is required")
	}
	if len(revision.Files) > MaximumAssignmentFiles {
		return invalidField("assignment_files", "must not contain more than 10 files")
	}
	keys := make(map[string]bool, len(revision.Files))
	for index, file := range revision.Files {
		if keys[file.ObjectKey] {
			return invalidField("assignment_files", "must not contain duplicate objects")
		}
		keys[file.ObjectKey] = true
		if file.RevisionID != revision.ID || file.Position != index+1 {
			return invalidField("assignment_files", "must be contiguous and belong to the revision")
		}
	}
	return nil
}

func (file AssignmentSubmissionFile) Validate(userID UserID) error {
	if err := validateAssignmentSubmissionFileID(file.ID); err != nil {
		return err
	}
	if err := validateAssignmentSubmissionRevisionID(file.RevisionID); err != nil {
		return err
	}
	if file.Position < 1 || file.Position > MaximumAssignmentFiles {
		return invalidField("assignment_file_position", "must be between 1 and 10")
	}
	if err := validateText("assignment_object_key", file.ObjectKey, true, maximumAssignmentObjectKey); err != nil {
		return err
	}
	prefix := "assignments/" + string(userID) + "/"
	if !strings.HasPrefix(file.ObjectKey, prefix) || strings.Contains(file.ObjectKey, "\\") ||
		strings.HasPrefix(file.ObjectKey, "/") || path.Clean(file.ObjectKey) != file.ObjectKey {
		return invalidField("assignment_object_key", "must be an opaque object owned by the learner")
	}
	if err := validateText("assignment_filename", file.Filename, true, maximumAssignmentFilename); err != nil {
		return err
	}
	if path.Base(file.Filename) != file.Filename || file.Filename == "." || file.Filename == ".." || strings.Contains(file.Filename, "\\") {
		return invalidField("assignment_filename", "must be a base filename")
	}
	if err := validateText("assignment_content_type", file.ContentType, true, maximumAssignmentContentType); err != nil {
		return err
	}
	if file.ContentType != strings.ToLower(file.ContentType) || !strings.Contains(file.ContentType, "/") {
		return invalidField("assignment_content_type", "must be a lowercase media type")
	}
	if file.SizeBytes < 1 || file.SizeBytes > MaximumAssignmentFileBytes {
		return invalidField("assignment_file_size", "must be between 1 byte and 50 MiB")
	}
	if !assignmentSHA256Pattern.MatchString(file.SHA256) {
		return invalidField("assignment_file_sha256", "must be a lowercase SHA-256 digest")
	}
	if file.CreatedAt.IsZero() {
		return invalidField("created_at", "is required")
	}
	return nil
}

func NewAssignmentGrade(
	id AssignmentGradeID,
	submission AssignmentSubmission,
	revisionID AssignmentSubmissionRevisionID,
	graderID UserID,
	score int,
	feedback string,
	supersedes *AssignmentGradeID,
	assignment Assignment,
	at time.Time,
) (AssignmentGrade, error) {
	outcome := AssignmentSubmissionFailed
	if score >= assignment.PassingScore {
		outcome = AssignmentSubmissionPassed
	}
	grade := AssignmentGrade{
		ID: id, SubmissionID: submission.ID, RevisionID: revisionID,
		GraderUserID: graderID, Score: score, Outcome: outcome,
		Feedback: feedback, SupersedesGradeID: supersedes, GradedAt: at.UTC(),
	}
	if err := grade.Validate(assignment); err != nil {
		return AssignmentGrade{}, err
	}
	if revisionID != submission.CurrentRevisionID {
		return AssignmentGrade{}, ErrAssignmentConflict
	}
	return grade, nil
}

func (grade AssignmentGrade) Validate(assignment Assignment) error {
	if err := validateAssignmentGradeID(grade.ID); err != nil {
		return err
	}
	if err := validateAssignmentSubmissionID(grade.SubmissionID); err != nil {
		return err
	}
	if err := validateAssignmentSubmissionRevisionID(grade.RevisionID); err != nil {
		return err
	}
	if err := validateUserID("grader_user_id", grade.GraderUserID); err != nil {
		return err
	}
	if grade.Score < 0 || grade.Score > assignment.MaximumScore {
		return invalidField("assignment_score", "must fit the assignment maximum")
	}
	want := AssignmentSubmissionFailed
	if grade.Score >= assignment.PassingScore {
		want = AssignmentSubmissionPassed
	}
	if grade.Outcome != want {
		return invalidField("assignment_grade_outcome", "must be derived from the score")
	}
	if err := validateText("assignment_feedback", grade.Feedback, true, maximumAssignmentFeedback); err != nil {
		return err
	}
	if grade.SupersedesGradeID != nil {
		if err := validateAssignmentGradeID(*grade.SupersedesGradeID); err != nil {
			return err
		}
		if *grade.SupersedesGradeID == grade.ID {
			return invalidField("supersedes_grade_id", "must differ from the grade")
		}
	}
	if grade.GradedAt.IsZero() {
		return invalidField("graded_at", "is required")
	}
	return nil
}

func validateAssignmentRepositoryURL(value string) error {
	if value == "" {
		return nil
	}
	if err := validateText("assignment_repository_url", value, true, maximumAssignmentRepositoryURL); err != nil {
		return err
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return invalidField("assignment_repository_url", "must be an absolute HTTPS URL without credentials or a fragment")
	}
	return nil
}

func validateAssignmentArtifacts(assignment Assignment, revision AssignmentSubmissionRevision) error {
	if assignment.RepositoryRequired && revision.RepositoryURL == "" {
		return invalidField("assignment_repository_url", "is required by the assignment")
	}
	if !assignment.FilesAllowed && len(revision.Files) > 0 {
		return invalidField("assignment_files", "are not allowed by the assignment")
	}
	if len(revision.Files) > assignment.MaximumFiles {
		return invalidField("assignment_files", "exceed the assignment maximum")
	}
	if revision.RepositoryURL == "" && len(revision.Files) == 0 {
		return invalidField("assignment_artifacts", "must include a repository or file")
	}
	return nil
}
