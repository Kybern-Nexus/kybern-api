package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const AcademyEnrollmentScope = "academy_enrollments"

// AcademyEnrollmentInspection is an intentionally read-only V1 inventory. It
// does not infer applications, reservations, payment amounts, student roles, or
// enrollment status from legacy rows.
type AcademyEnrollmentInspection struct {
	Snapshot               Snapshot         `json:"snapshot"`
	CutoverAt              time.Time        `json:"cutover_at"`
	Status                 string           `json:"status"`
	Cohorts                int64            `json:"cohorts"`
	Students               int64            `json:"students"`
	BillingRecords         int64            `json:"billing_records"`
	PaymentHistoryRows     int64            `json:"payment_history_rows"`
	ActiveStudents         int64            `json:"active_students"`
	NonActiveStudents      int64            `json:"non_active_students"`
	GraduatedStudents      int64            `json:"graduated_students"`
	ManuallyLockedStudents int64            `json:"manually_locked_students"`
	StudentsWithoutBilling int64            `json:"students_without_billing"`
	BillingWithoutStudent  int64            `json:"billing_without_student"`
	PaymentsWithoutStudent int64            `json:"payments_without_student"`
	UnknownStudentStatus   int64            `json:"unknown_student_status"`
	InvalidRelationships   int64            `json:"invalid_relationships"`
	Reasons                map[string]int64 `json:"reasons"`
	EnrollmentImportReady  bool             `json:"enrollment_import_ready"`
	BillingReconciled      bool             `json:"billing_reconciled"`
	StudentRolesAssigned   bool             `json:"student_roles_assigned"`
	TargetWritten          bool             `json:"target_written"`
	FullMigrationComplete  bool             `json:"full_migration_complete"`
}

type enrollmentSourceStudent struct {
	ID             *string    `json:"id"`
	CohortID       *string    `json:"cohort_id"`
	Status         *string    `json:"status"`
	CreatedAt      *time.Time `json:"created_at"`
	ManuallyLocked *string    `json:"is_manually_locked"`
	cohortPresent  bool
}
type enrollmentSourceBilling struct {
	StudentID *string `json:"student_id"`
	Status    *string `json:"billing_status"`
}
type enrollmentSourcePayment struct {
	StudentID *string `json:"student_id"`
}

func InspectAcademyEnrollments(ctx context.Context, sourceURL string, cutover time.Time) (AcademyEnrollmentInspection, error) {
	return inspectAcademyEnrollmentRows(ctx, sourceURL, cutover, nil)
}

func inspectAcademyEnrollmentRows(ctx context.Context, sourceURL string, cutover time.Time, visit func(enrollmentSourceStudent)) (AcademyEnrollmentInspection, error) {
	if cutover.IsZero() || cutover.After(time.Now()) {
		return AcademyEnrollmentInspection{}, ErrConfig
	}
	conn, tx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return AcademyEnrollmentInspection{}, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	return readAcademyEnrollmentRows(ctx, tx, name, cutover, visit)
}

func readAcademyEnrollmentRows(ctx context.Context, tx pgx.Tx, name string, cutover time.Time, visit func(enrollmentSourceStudent)) (AcademyEnrollmentInspection, error) {
	if _, err := tx.Exec(ctx, `SET LOCAL TIME ZONE 'UTC'; SET LOCAL statement_timeout='10s'`); err != nil {
		return AcademyEnrollmentInspection{}, ErrSource
	}
	queries := []string{
		`SELECT id::text FROM public.cohorts`,
		`SELECT id::text,cohort_id::text,status,created_at,is_manually_locked::text FROM public.students`,
		`SELECT student_id::text,billing_status FROM public.student_billing`,
		`SELECT student_id::text FROM public.payment_history`,
	}
	var total int64
	for _, query := range queries {
		var count, largest, size int64
		if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(octet_length(row_to_json(s)::text)),0),COALESCE(sum(octet_length(row_to_json(s)::text)),0) FROM (`+query+`) s`).Scan(&count, &largest, &size); err != nil || count > 10000 || largest > 1048576 || size > 67108864-total {
			return AcademyEnrollmentInspection{}, ErrSource
		}
		total += size
	}
	pinned := pinForSource(tx)
	r := AcademyEnrollmentInspection{Snapshot: Snapshot{Scope: AcademyEnrollmentScope, SourceCommit: pinned.Commit, MigrationTree: pinned.MigrationTree, Database: name}, CutoverAt: cutover.UTC(), Status: "review_required", Reasons: map[string]int64{}}
	digest := sha256.New()
	digest.Write([]byte("kybern-v1/academy-enrollment-snapshot/v1\n"))
	cohorts, students, billing := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for index, query := range queries {
		rows, err := tx.Query(ctx, `SELECT row_to_json(s)::text FROM (`+query+`) s ORDER BY row_to_json(s)::text COLLATE "C"`)
		if err != nil {
			return AcademyEnrollmentInspection{}, ErrSource
		}
		digest.Write([]byte(string(rune('0'+index)) + "\n"))
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				rows.Close()
				return AcademyEnrollmentInspection{}, ErrSource
			}
			digest.Write([]byte(raw))
			digest.Write([]byte("\n"))
			switch index {
			case 0:
				var v struct {
					ID *string `json:"id"`
				}
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalLegacyInteger(v.ID) || cohorts[*v.ID] {
					rows.Close()
					return AcademyEnrollmentInspection{}, ErrSource
				}
				cohorts[*v.ID] = true
				r.Cohorts++
			case 1:
				var v enrollmentSourceStudent
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalUUID(stringValue(v.ID)) || students[stringValue(v.ID)] {
					rows.Close()
					return AcademyEnrollmentInspection{}, ErrSource
				}
				students[*v.ID] = true
				v.cohortPresent = cohorts[stringValue(v.CohortID)]
				r.Students++
				inspectEnrollmentStudent(v, cohorts, cutover, &r)
				if visit != nil {
					visit(v)
				}
			case 2:
				var v enrollmentSourceBilling
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalUUID(stringValue(v.StudentID)) || billing[stringValue(v.StudentID)] {
					rows.Close()
					return AcademyEnrollmentInspection{}, ErrSource
				}
				billing[*v.StudentID] = true
				r.BillingRecords++
				if !students[*v.StudentID] {
					r.BillingWithoutStudent++
					r.InvalidRelationships++
					r.Reasons["billing_student_missing"]++
				}
				if s := strings.ToLower(strings.TrimSpace(stringValue(v.Status))); s != "good_standing" && s != "payment_locked" && s != "paid_in_full" {
					r.Reasons["billing_status_unknown"]++
				}
			case 3:
				var v enrollmentSourcePayment
				if json.Unmarshal([]byte(raw), &v) != nil || !canonicalUUID(stringValue(v.StudentID)) {
					rows.Close()
					return AcademyEnrollmentInspection{}, ErrSource
				}
				r.PaymentHistoryRows++
				if !students[*v.StudentID] {
					r.PaymentsWithoutStudent++
					r.InvalidRelationships++
					r.Reasons["payment_student_missing"]++
				}
			}
		}
		if rows.Err() != nil {
			rows.Close()
			return AcademyEnrollmentInspection{}, ErrSource
		}
		rows.Close()
	}
	for id := range students {
		if !billing[id] {
			r.StudentsWithoutBilling++
			r.Reasons["student_billing_missing"]++
		}
	}
	r.Snapshot.Rows = r.Students
	r.Snapshot.SHA256 = hex.EncodeToString(digest.Sum(nil))
	return r, nil
}

func inspectEnrollmentStudent(v enrollmentSourceStudent, cohorts map[string]bool, cutover time.Time, r *AcademyEnrollmentInspection) {
	if v.CohortID == nil || !cohorts[*v.CohortID] {
		r.InvalidRelationships++
		r.Reasons["student_cohort_missing"]++
	}
	if v.CreatedAt == nil || v.CreatedAt.IsZero() || v.CreatedAt.After(cutover) {
		r.Reasons["student_created_at_invalid"]++
	}
	status := strings.ToLower(strings.TrimSpace(stringValue(v.Status)))
	if status == "active" {
		r.ActiveStudents++
	} else if status == "graduated" {
		r.GraduatedStudents++
		r.Reasons["historical_graduation_review_required"]++
	} else if status == "suspended" || status == "probation" || status == "disqualified" {
		r.NonActiveStudents++
	} else {
		r.UnknownStudentStatus++
		r.Reasons["student_status_unknown"]++
	}
	if strings.EqualFold(strings.TrimSpace(stringValue(v.ManuallyLocked)), "true") {
		r.ManuallyLockedStudents++
	} else if value := strings.TrimSpace(stringValue(v.ManuallyLocked)); value != "" && !strings.EqualFold(value, "false") {
		r.Reasons["student_lock_invalid"]++
	}
}
