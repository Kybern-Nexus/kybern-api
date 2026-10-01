package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// This is a source inventory, not assignment approval or enrollment/grade
// reconciliation. No student work or identifiers are emitted in the report.
type AcademyAssignmentInspection struct {
	Snapshot                     Snapshot         `json:"snapshot"`
	CutoverAt                    time.Time        `json:"cutover_at"`
	Status                       string           `json:"status"`
	Cohorts                      int64            `json:"cohorts"`
	Weeks                        int64            `json:"weeks"`
	Students                     int64            `json:"students"`
	DefinitionCandidates         int64            `json:"definition_candidates"`
	SubmissionOnlyDefinitions    int64            `json:"submission_only_definitions"`
	MissingInstructions          int64            `json:"missing_instructions"`
	MissingDueDates              int64            `json:"missing_due_dates"`
	DueDatesWithoutDefinition    int64            `json:"due_dates_without_definition"`
	RepeatedStudentWeekRows      int64            `json:"repeated_student_week_rows"`
	InvalidSubmissionRows        int64            `json:"invalid_submission_rows"`
	GradeReviewRows              int64            `json:"grade_review_rows"`
	FileManifestReviewRows       int64            `json:"file_manifest_review_rows"`
	SubmissionTimestampFallbacks int64            `json:"submission_timestamp_fallbacks"`
	Reasons                      map[string]int64 `json:"reasons"`
	DefinitionsApproved          bool             `json:"definitions_approved"`
	EnrollmentVerified           bool             `json:"enrollment_verified"`
	FilesVerified                bool             `json:"files_verified"`
	TargetWritten                bool             `json:"target_written"`
	FullMigrationComplete        bool             `json:"full_migration_complete"`
}

type assignmentSourceCohort struct {
	ID        *string    `json:"id"`
	CreatedAt *time.Time `json:"created_at"`
}
type assignmentSourceWeek struct {
	ID           *string    `json:"id"`
	CohortID     *string    `json:"cohort_id"`
	Title        *string    `json:"title"`
	Instructions *string    `json:"assignment_instructions"`
	CreatedAt    *time.Time `json:"created_at"`
	UpdatedAt    *time.Time `json:"updated_at"`
	DueAt        *time.Time `json:"assignment_due_date"`
}
type assignmentSourceStudent struct {
	ID       *string `json:"id"`
	CohortID *string `json:"cohort_id"`
}
type assignmentSourceSubmission struct {
	ID         *string    `json:"id"`
	StudentID  *string    `json:"student_id"`
	WeekID     *string    `json:"week_id"`
	Repository *string    `json:"github_url"`
	Status     *string    `json:"status"`
	Feedback   *string    `json:"admin_feedback"`
	CreatedAt  *time.Time `json:"created_at"`
	Score      *string    `json:"score"`
	Files      *string    `json:"submission_file_keys"`
	Comment    *string    `json:"comment"`
}

// InspectAcademyAssignments reads the complete bounded projection in one pinned
// repeatable-read, read-only source transaction. In particular, it never reads
// student credentials, contact details or recovery state.
func InspectAcademyAssignments(ctx context.Context, sourceURL string, cutover time.Time) (AcademyAssignmentInspection, error) {
	return inspectAcademyAssignmentRows(ctx, sourceURL, cutover, nil, nil)
}

// Visitors observe exactly the hashed rows. They must not write or treat any
// collected row as verified until the complete inspection succeeds.
func inspectAcademyAssignmentRows(ctx context.Context, sourceURL string, cutover time.Time, visitWeek func(assignmentSourceWeek), visitSubmission func(assignmentSourceSubmission)) (AcademyAssignmentInspection, error) {
	if cutover.IsZero() || cutover.After(time.Now()) {
		return AcademyAssignmentInspection{}, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, tx, name, e := openSource(ctx, sourceURL)
	if e != nil {
		return AcademyAssignmentInspection{}, e
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	if _, e := tx.Exec(ctx, `SET LOCAL TIME ZONE 'UTC'; SET LOCAL statement_timeout='10s'`); e != nil {
		return AcademyAssignmentInspection{}, ErrSource
	}
	pin := sourceManifest()
	r := AcademyAssignmentInspection{Snapshot: Snapshot{Scope: "academy_assignments", SourceCommit: pin.Commit, MigrationTree: pin.MigrationTree, Database: name}, CutoverAt: cutover.UTC(), Status: "review_required", Reasons: map[string]int64{}}
	// Projections are fixed code, never user-controlled SQL. Each row is hashed
	// before interpretation, preserving null/empty values and untrimmed content.
	queries := []string{
		`SELECT id::text,created_at FROM public.cohorts`,
		`SELECT id::text,cohort_id::text,title,assignment_instructions,created_at,updated_at,assignment_due_date FROM public.cohort_weeks`,
		`SELECT id::text,cohort_id::text FROM public.students`,
		`SELECT id::text,student_id::text,week_id::text,github_url,status,admin_feedback,created_at,score::text,submission_file_keys::text,comment FROM public.assignments`,
	}
	var total int64
	for _, q := range queries {
		var count, largest, size int64
		if e := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(octet_length(row_to_json(s)::text)),0),COALESCE(sum(octet_length(row_to_json(s)::text)),0) FROM (`+q+`) s`).Scan(&count, &largest, &size); e != nil || count > 10000 || largest > 1048576 || size > 67108864-total {
			return AcademyAssignmentInspection{}, ErrSource
		}
		total += size
	}
	digest := sha256.New()
	digest.Write([]byte("kybern-v1/academy-assignment-snapshot/v1\n"))
	cohorts := map[string]bool{}
	weeks := map[string]assignmentSourceWeek{}
	students := map[string]assignmentSourceStudent{}
	seen := map[string]bool{}
	pairs := map[string]bool{}
	submittedWeeks := map[string]bool{}
	for table, q := range queries {
		digest.Write([]byte(strconv.Itoa(table) + "\n"))
		rows, e := tx.Query(ctx, `SELECT row_to_json(s)::text FROM (`+q+`) s ORDER BY id COLLATE "C",row_to_json(s)::text COLLATE "C"`)
		if e != nil {
			return AcademyAssignmentInspection{}, ErrSource
		}
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				rows.Close()
				return AcademyAssignmentInspection{}, ErrSource
			}
			digest.Write([]byte(raw))
			digest.Write([]byte("\n"))
			valid := true
			switch table {
			case 0:
				var c assignmentSourceCohort
				valid = json.Unmarshal([]byte(raw), &c) == nil && canonicalLegacyInteger(c.ID) && !cohorts[stringValue(c.ID)]
				if valid {
					cohorts[*c.ID] = true
					r.Cohorts++
				}
			case 1:
				var w assignmentSourceWeek
				valid = json.Unmarshal([]byte(raw), &w) == nil && canonicalLegacyInteger(w.ID)
				if _, duplicate := weeks[stringValue(w.ID)]; duplicate {
					valid = false
				}
				if valid {
					weeks[*w.ID] = w
					if visitWeek != nil {
						visitWeek(w)
					}
					r.Weeks++
					if !cohorts[stringValue(w.CohortID)] {
						r.Reasons["week_cohort_missing"]++
					}
				}
			case 2:
				var s assignmentSourceStudent
				valid = json.Unmarshal([]byte(raw), &s) == nil && canonicalUUID(stringValue(s.ID))
				if _, duplicate := students[stringValue(s.ID)]; duplicate {
					valid = false
				}
				if valid {
					students[*s.ID] = s
					r.Students++
					if !cohorts[stringValue(s.CohortID)] {
						r.Reasons["student_cohort_missing"]++
					}
				}
			case 3:
				var s assignmentSourceSubmission
				valid = json.Unmarshal([]byte(raw), &s) == nil
				if valid {
					r.Snapshot.Rows++
					bad := false
					flag := func(reason string) { r.Reasons[reason]++; bad = true }
					if !canonicalUUID(stringValue(s.ID)) || seen[stringValue(s.ID)] {
						flag("submission_id_invalid_or_duplicate")
					}
					seen[stringValue(s.ID)] = true
					w, weekFound := weeks[stringValue(s.WeekID)]
					student, studentFound := students[stringValue(s.StudentID)]
					if !weekFound {
						flag("submission_week_missing")
					} else {
						submittedWeeks[stringValue(s.WeekID)] = true
					}
					if !studentFound {
						flag("submission_student_missing")
					}
					if weekFound && studentFound && (!cohorts[stringValue(w.CohortID)] || stringValue(w.CohortID) != stringValue(student.CohortID)) {
						flag("submission_cohort_mismatch")
					}
					pair := stringValue(s.StudentID) + "\x00" + stringValue(s.WeekID)
					if pairs[pair] {
						r.RepeatedStudentWeekRows++
						flag("repeated_student_week")
					}
					pairs[pair] = true
					inspectAssignmentSubmission(s, cutover, &r, flag)
					if bad {
						r.InvalidSubmissionRows++
					}
					if visitSubmission != nil {
						visitSubmission(s)
					}
				}
			}
			if !valid {
				rows.Close()
				return AcademyAssignmentInspection{}, ErrSource
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return AcademyAssignmentInspection{}, ErrSource
		}
	}
	for id, w := range weeks {
		hasInstructions := strings.TrimSpace(stringValue(w.Instructions)) != ""
		if !hasInstructions && !submittedWeeks[id] {
			if w.DueAt != nil {
				r.DueDatesWithoutDefinition++
			}
			continue
		}
		r.DefinitionCandidates++
		if !hasInstructions {
			r.SubmissionOnlyDefinitions++
			r.MissingInstructions++
		}
		if w.DueAt == nil {
			r.MissingDueDates++
		}
		if w.DueAt != nil && w.CreatedAt != nil && !w.DueAt.After(*w.CreatedAt) {
			r.Reasons["due_not_after_week_creation"]++
		}
	}
	r.Snapshot.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return r, nil
}

func inspectAssignmentSubmission(s assignmentSourceSubmission, cutover time.Time, r *AcademyAssignmentInspection, flag func(string)) {
	status := strings.ToLower(strings.TrimSpace(stringValue(s.Status)))
	switch status {
	case "passed", "failed":
		r.GradeReviewRows++ // No grader, grade time or passing threshold inferred.
		if s.Score == nil {
			flag("terminal_score_missing")
		}
	case "pending":
		if s.Score != nil {
			flag("pending_score_present")
		}
	default:
		flag("submission_status_unknown")
	}
	if s.Score != nil {
		n, e := strconv.Atoi(*s.Score)
		if e != nil || n < 0 || n > 100 {
			flag("score_out_of_range")
		}
	}
	if s.CreatedAt == nil {
		r.SubmissionTimestampFallbacks++
	} else if s.CreatedAt.IsZero() || s.CreatedAt.After(cutover) {
		flag("submission_timestamp_invalid")
	}
	files := strings.TrimSpace(stringValue(s.Files))
	if files != "" && files != "{}" {
		r.FileManifestReviewRows++
	}
	if strings.TrimSpace(stringValue(s.Repository)) == "" && (files == "" || files == "{}") {
		flag("submission_artifacts_missing")
	}
}
