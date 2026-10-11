package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/jackc/pgx/v5"
)

const PendingApplicationScope = "academy_pending_applications"
const PermissionApplyPendingApplications = "academy.legacy_application.apply"

type pendingFields map[string]*string
type pendingSource struct {
	rows           map[string]pendingFields
	accounts       map[string][]SourcePrincipalRef
	paidEmails     map[string]bool
	paidReferences map[string]bool
	paidWaitlist   map[string]bool
}

// InspectPendingApplications emits a bounded checksum/count, never form PII.
// Financial and account references are hashed with profiles, even if they do
// not contribute to source_rows, so unpaid eligibility cannot change unnoticed.
func InspectPendingApplications(ctx context.Context, url string) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, tx, name, err := openSource(ctx, url)
	if err != nil {
		return Snapshot{}, err
	}
	defer conn.Close(context.Background())
	defer tx.Rollback(context.Background())
	_, s, err := readPendingSource(ctx, tx, name)
	return s, err
}

func readPendingSource(ctx context.Context, tx pgx.Tx, name string) (pendingSource, Snapshot, error) {
	s := pendingSource{rows: map[string]pendingFields{}, accounts: map[string][]SourcePrincipalRef{}, paidEmails: map[string]bool{}, paidReferences: map[string]bool{}, paidWaitlist: map[string]bool{}}
	if _, err := tx.Exec(ctx, `SET LOCAL TIME ZONE 'UTC'; SET LOCAL statement_timeout='10s'`); err != nil {
		return s, Snapshot{}, ErrSource
	}
	queries := []struct{ name, sql string }{
		{"cohort_applications", `SELECT id::text,first_name,last_name,email,phone,role,goal,reference,payment_status,created_at::text,experience_level,has_laptop::text FROM public.cohort_applications`},
		{"waitlist", `SELECT id::text,name,email,whatsapp_number,joined_at::text,deposit_paid::text,total_amount_paid::text FROM public.waitlist`},
		{"users", `SELECT id::text,email FROM public.users`},
		{"students", `SELECT id::text,email FROM public.students`},
		{"student_billing", `SELECT student_id::text,total_paid::text FROM public.student_billing`},
		{"payment_history", `SELECT id::text,student_id::text,reference_id FROM public.payment_history`},
		{"waitlist_transactions", `SELECT id::text,waitlist_id::text,reference FROM public.waitlist_transactions`},
	}
	var size int64
	for _, q := range queries {
		var n, largest, bytes int64
		if err := tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(octet_length(row_to_json(s)::text)),0),COALESCE(sum(octet_length(row_to_json(s)::text)),0) FROM (`+q.sql+`) s`).Scan(&n, &largest, &bytes); err != nil || n > 10000 || largest > 1048576 || bytes > 67108864-size {
			return s, Snapshot{}, ErrSource
		}
		size += bytes
	}
	h := sha256.New()
	h.Write([]byte("kybern-v1/pending-applications/v1\n"))
	studentEmails := map[string]string{}
	paidStudents := map[string]bool{}
	for _, q := range queries {
		rows, err := tx.Query(ctx, `SELECT row_to_json(s)::text FROM (`+q.sql+`) s ORDER BY row_to_json(s)::text COLLATE "C"`)
		if err != nil {
			return s, Snapshot{}, ErrSource
		}
		h.Write([]byte(q.name + "\n"))
		for rows.Next() {
			var raw string
			var f pendingFields
			if rows.Scan(&raw) != nil || json.Unmarshal([]byte(raw), &f) != nil {
				rows.Close()
				return s, Snapshot{}, ErrSource
			}
			h.Write([]byte(raw + "\n"))
			id := stringValue(f["id"])
			email, _ := identity.NormalizeEmail(stringValue(f["email"]))
			switch q.name {
			case "cohort_applications", "waitlist":
				key := q.name + ":" + id
				if _, exists := s.rows[key]; exists {
					rows.Close()
					return s, Snapshot{}, ErrSource
				}
				s.rows[key] = f
				if q.name == "cohort_applications" && strings.ToLower(strings.TrimSpace(stringValue(f["payment_status"]))) != "pending" {
					s.paidEmails[email] = true
				}
			case "users", "students":
				s.accounts[email] = append(s.accounts[email], SourcePrincipalRef{Table: q.name, ID: id})
				if q.name == "students" {
					studentEmails[id] = email
					// Existing student evidence has precedence over an unpaid form.
					// Never downgrade unresolved enrollment/financial history.
					s.paidEmails[email] = true
				}
			case "student_billing":
				if !zeroPendingMoney(stringValue(f["total_paid"])) {
					paidStudents[stringValue(f["student_id"])] = true
				}
			case "payment_history":
				paidStudents[stringValue(f["student_id"])] = true
				s.paidReferences[strings.TrimSpace(stringValue(f["reference_id"]))] = true
			case "waitlist_transactions":
				s.paidWaitlist[stringValue(f["waitlist_id"])] = true
				s.paidReferences[strings.TrimSpace(stringValue(f["reference"]))] = true
			}
		}
		if rows.Err() != nil {
			rows.Close()
			return s, Snapshot{}, ErrSource
		}
		rows.Close()
	}
	for id := range paidStudents {
		s.paidEmails[studentEmails[id]] = true
	}
	for key, f := range s.rows {
		if strings.HasPrefix(key, "waitlist:") && (stringValue(f["deposit_paid"]) != "false" || !zeroPendingMoney(stringValue(f["total_amount_paid"])) || s.paidWaitlist[stringValue(f["id"])]) {
			email, _ := identity.NormalizeEmail(stringValue(f["email"]))
			s.paidEmails[email] = true
		}
	}
	p := sourceManifest()
	return s, Snapshot{Scope: PendingApplicationScope, SourceCommit: p.Commit, MigrationTree: p.MigrationTree, Database: name, Rows: int64(len(s.rows)), SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// Decimal zero only; malformed, negative or null aggregates fail closed.
func zeroPendingMoney(v string) bool {
	if v == "" {
		return false
	}
	parts := strings.Split(v, ".")
	if len(parts) > 2 || len(parts[0]) == 0 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if c != '0' {
				return false
			}
		}
	}
	return true
}

func pendingDate(v string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999Z07:00", "2006-01-02 15:04:05.999999999Z07", "2006-01-02 15:04:05.999999999"} {
		if at, e := time.Parse(layout, v); e == nil && projectionDate(at) {
			return at.UTC(), nil
		}
	}
	return time.Time{}, ErrInvalidRow
}

func unpaidApplicant(c Config, table, id string, s pendingSource) (string, time.Time, error) {
	f, ok := s.rows[table+":"+id]
	if !ok {
		return "", time.Time{}, ErrSource
	}
	email, e := identity.NormalizeEmail(stringValue(f["email"]))
	if e != nil || s.paidEmails[email] {
		return "", time.Time{}, ErrInvalidRow
	}
	date := stringValue(f["created_at"])
	if table == "waitlist" {
		date = stringValue(f["joined_at"])
	}
	at, e := pendingDate(date)
	if e != nil || at.After(c.CutoverAt) {
		return "", time.Time{}, ErrInvalidRow
	}
	if table == "cohort_applications" {
		ref := strings.TrimSpace(stringValue(f["reference"]))
		if ref != "" && s.paidReferences[ref] {
			return "", time.Time{}, ErrInvalidRow
		}
	}
	return email, at, nil
}

func pendingGraph(c PendingApplicationReview, d PendingApplicationDecision, s pendingSource) (academy.LegacyApplicationGraph, string, error) {
	email, at, e := unpaidApplicant(c.Config, d.SourceTable, d.SourceID, s)
	if e != nil {
		return academy.LegacyApplicationGraph{}, "", e
	}
	f := s.rows[d.SourceTable+":"+d.SourceID]
	a := academy.Application{ID: academy.ApplicationID(financialEntityID(c.Config, "unpaid-application", d.SourceTable, d.SourceID)), CohortID: academy.CohortID(d.CohortID), CourseID: academy.CourseID(d.CourseID), ApplicantUserID: academy.UserID(d.UserID), PaymentPlan: academy.PaymentPlanFull, Status: academy.ApplicationStatusDraft, StartedAt: at, CreatedAt: at, UpdatedAt: at}
	p := academy.ApplicationProfile{ID: academy.ApplicationProfileID(financialEntityID(c.Config, "unpaid-profile", d.SourceTable, d.SourceID)), ApplicationID: a.ID, CreatedAt: at, UpdatedAt: at}
	if d.SourceTable == "cohort_applications" {
		a.Status = academy.ApplicationStatusExpired
		a.SubmittedAt = &at
		a.ExpiredAt = &c.CutoverAt
		a.UpdatedAt = c.CutoverAt
		p.FirstName = strings.TrimSpace(stringValue(f["first_name"]))
		p.LastName = strings.TrimSpace(stringValue(f["last_name"]))
		p.Phone = strings.TrimSpace(stringValue(f["phone"]))
		p.CurrentRole = strings.TrimSpace(stringValue(f["role"]))
		p.LearningGoal = strings.TrimSpace(stringValue(f["goal"]))
		p.ExperienceLevel = strings.TrimSpace(stringValue(f["experience_level"]))
		if f["has_laptop"] != nil {
			v := stringValue(f["has_laptop"])
			if v != "true" && v != "false" {
				return academy.LegacyApplicationGraph{}, "", ErrInvalidRow
			}
			b := v == "true"
			p.HasLaptop = &b
		}
	} else {
		if d.FirstName == "" || d.LastName == "" || strings.TrimSpace(d.FirstName+" "+d.LastName) != strings.TrimSpace(stringValue(f["name"])) {
			return academy.LegacyApplicationGraph{}, "", ErrInvalidRow
		}
		p.FirstName = d.FirstName
		p.LastName = d.LastName
		p.Phone = strings.TrimSpace(stringValue(f["whatsapp_number"]))
	}
	g := academy.LegacyApplicationGraph{Application: a, Profile: p}
	if g.Validate() != nil {
		return g, "", ErrInvalidRow
	}
	return g, email, nil
}
