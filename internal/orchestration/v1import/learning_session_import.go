package v1import

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

type LearningSessionReport struct {
	Status                  string `json:"status"`
	SourceSessions          int    `json:"source_sessions"`
	SourceAttendance        int    `json:"source_attendance"`
	SourceWeekRecordings    int    `json:"source_week_recordings"`
	HeldSessions            int    `json:"held_sessions"`
	HeldAttendance          int    `json:"held_attendance"`
	HeldRecordings          int    `json:"held_recordings"`
	Imported                int    `json:"imported"`
	Compared                int    `json:"compared"`
	Recordings              int    `json:"recordings"`
	RecordingAliases        int    `json:"recording_aliases"`
	Attendance              int    `json:"attendance"`
	TimestampFallbacks      int    `json:"timestamp_fallbacks"`
	TargetWritten           bool   `json:"target_written"`
	HistoricalTargetMatches bool   `json:"historical_target_matches"`
	MediaBytesVerified      bool   `json:"media_bytes_verified"`
	FullMigrationComplete   bool   `json:"full_migration_complete"`
}

func RunLearningSessions(ctx context.Context, v VerifiedLearningSessions, sourceURL, targetURL, mode string) (LearningSessionReport, error) {
	blocked := LearningSessionReport{Status: "blocked"}
	if v.validate(time.Now()) != nil || (mode != "validate" && mode != "apply" && mode != "reconcile") || mode != "validate" && v.config.Version != 2 {
		return blocked, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	conn, sourceTx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return blocked, err
	}
	defer conn.Close(context.Background())
	defer sourceTx.Rollback(context.Background())
	s, err := readLearningSessions(ctx, sourceTx, name)
	if err != nil {
		return blocked, err
	}
	c := v.config
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 || len(c.Sessions) != len(s.Sessions) || len(c.Attendance) != len(s.Attendance) || len(c.WeekRecordings) != learningWeekRecordingCount(s) {
		return blocked, ErrSource
	}
	r := LearningSessionReport{Status: "validated", SourceSessions: len(s.Sessions), SourceAttendance: len(s.Attendance), SourceWeekRecordings: len(c.WeekRecordings)}
	n := 0
	for _, d := range c.Sessions {
		if _, ok := s.Sessions[d.SourceID]; !ok {
			return blocked, ErrSource
		}
		if d.Disposition == "hold" {
			r.HeldSessions++
		} else {
			n++
		}
		if d.Recording != nil && d.Recording.Disposition == "hold" {
			r.HeldRecordings++
		}
	}
	for _, d := range c.Attendance {
		if _, ok := s.Attendance[d.SourceID]; !ok {
			return blocked, ErrSource
		}
		if d.Disposition == "hold" {
			r.HeldAttendance++
		}
	}
	for _, d := range c.WeekRecordings {
		w, ok := s.Weeks[d.SourceID]
		if !ok || stringValue(w.RecordingURL) == "" {
			return blocked, ErrSource
		}
		if d.Disposition == "hold" {
			r.HeldRecordings++
		}
	}
	if mode != "validate" && n == 0 {
		return blocked, ErrConfig
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer db.Close()
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if mode != "apply" {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY`); err != nil {
				return ErrUnavailable
			}
		}
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='20s'`); err != nil {
			return ErrUnavailable
		}
		if mode == "apply" {
			var locked bool
			if tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(730003,17)`).Scan(&locked) != nil {
				return ErrUnavailable
			}
			if !locked {
				return ErrBusy
			}
			if identity.LockMigrationAuthorization(ctx, tx) != nil {
				return ErrUnavailable
			}
			if _, err := tx.Exec(ctx, `LOCK TABLE academy.cohorts,academy.courses,academy.curriculum_versions,academy.curriculum_weeks,academy.enrollments,academy.class_sessions,academy.class_session_recordings,academy.attendance_records,academy.legacy_session_receipts,academy.legacy_attendance_receipts,shared.legacy_id_mappings IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return ErrUnavailable
			}
		}
		check := func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if v.validate(time.Now()) != nil {
				return ErrConfig
			}
			for _, p := range []string{identity.PermissionImportLegacyPrincipals, PermissionApplyLearningHistory, academy.PermissionSessionManage} {
				if err := checkTargetPermission(ctx, tx, c.Config, p); err != nil {
					return err
				}
			}
			return nil
		}
		if err := check(); err != nil {
			return err
		}
		registry := migration.NewLegacyIDRepository(tx)
		graphs := map[string]*academy.LegacySessionGraph{}
		var mappings []migration.LegacyIDMappingRequest
		add := func(table, source, target, id string, alias bool) {
			method := migration.LegacyIDMappingSynthetic
			if alias {
				method = migration.LegacyIDMappingAlias
			}
			mappings = append(mappings, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: table, SourceID: source, TargetEntity: target}, TargetID: id, Method: method, CreatedByRunID: c.RunID})
		}
		for _, d := range c.Sessions {
			if d.Disposition == "hold" {
				continue
			}
			row := s.Sessions[d.SourceID]
			w, ok := s.Weeks[stringValue(row.WeekID)]
			if !ok {
				return ErrSource
			}
			week, err := learningPrerequisite(ctx, tx, registry, "cohort_weeks", stringValue(row.WeekID), "academy.curriculum_weeks", "academy_catalogue")
			if err != nil {
				return err
			}
			course, version, starts, ends, err := academy.LegacySessionRoute(ctx, tx, academy.CurriculumWeekID(week))
			if err != nil {
				return ErrTarget
			}
			cohortCourse, err := learningPrerequisite(ctx, tx, registry, "cohorts", stringValue(w.CohortID), "academy.courses", "academy_catalogue")
			if err != nil || cohortCourse != string(course) {
				return ErrTarget
			}
			if err := learningActor(ctx, tx, registry, d.Creator); err != nil {
				return err
			}
			if d.Recording != nil && d.Recording.Disposition == "publish" {
				if err := learningActor(ctx, tx, registry, d.Recording.Publisher); err != nil {
					return err
				}
			}
			g, fallbacks, err := learningSessionGraph(c, d, row, course, version, academy.CurriculumWeekID(week))
			if err != nil {
				return err
			}
			if g.Session.StartsAt.Before(starts) || g.Session.EndsAt.After(ends) {
				return ErrSource
			}
			r.TimestampFallbacks += fallbacks
			graphs[d.SourceID] = &g
			add("class_sessions", d.SourceID, "academy.class_sessions", string(g.Session.ID), false)
			for _, rec := range g.Recordings {
				add("class_sessions", d.SourceID, "academy.class_session_recordings", string(rec.ID), false)
			}
		}
		for _, d := range c.WeekRecordings {
			if d.Disposition == "hold" {
				continue
			}
			w := s.Weeks[d.SourceID]
			g := graphs[d.SessionSourceID]
			if g == nil || stringValue(s.Sessions[d.SessionSourceID].WeekID) != d.SourceID {
				return ErrSource
			}
			if d.Disposition == "alias" {
				if len(g.Recordings) != 1 || g.Recordings[0].URL != strings.TrimSpace(stringValue(w.RecordingURL)) {
					return ErrSource
				}
				add("cohort_weeks", d.SourceID, "academy.class_session_recordings", string(g.Recordings[0].ID), true)
				r.RecordingAliases++
				continue
			}
			// A week URL does not identify one session when the week contains
			// multiple sessions. Such rows must be held, never guessed.
			count := 0
			for _, row := range s.Sessions {
				if stringValue(row.WeekID) == d.SourceID {
					count++
				}
			}
			if count != 1 || stringValue(s.Sessions[d.SessionSourceID].Visibility) != "published" {
				return ErrSource
			}
			if err := learningActor(ctx, tx, registry, d.Recording.Publisher); err != nil {
				return err
			}
			rec, err := learningRecording(c, "cohort_weeks", d.SourceID, stringValue(w.RecordingURL), d.Recording, g.Session, len(g.Recordings)+1)
			if err != nil {
				return err
			}
			g.Recordings = append(g.Recordings, rec)
			add("cohort_weeks", d.SourceID, "academy.class_session_recordings", string(rec.ID), false)
		}
		for _, d := range c.Attendance {
			if d.Disposition == "hold" {
				continue
			}
			row := s.Attendance[d.SourceID]
			g := graphs[stringValue(row.SessionID)]
			if g == nil {
				return ErrSource
			}
			student, ok := s.Students[stringValue(row.StudentID)]
			if !ok {
				return ErrSource
			}
			user, err := learningPrerequisite(ctx, tx, registry, "students", stringValue(row.StudentID), "auth.users", IdentityScope)
			if err != nil {
				return err
			}
			mapped, err := learningPrerequisite(ctx, tx, registry, "students", stringValue(row.StudentID), "academy.enrollments", "academy_enrollment_apply")
			if err != nil || mapped != d.EnrollmentID {
				return ErrTarget
			}
			e, _, _, receipt, err := academy.LegacyCapstoneContext(ctx, tx, academy.EnrollmentID(d.EnrollmentID))
			if err != nil || !receipt || string(e.UserID) != user || e.CourseID != g.Session.CourseID || stringValue(student.CohortID) != stringValue(s.Weeks[stringValue(s.Sessions[stringValue(row.SessionID)].WeekID)].CohortID) {
				return ErrTarget
			}
			joined := row.JoinedAt
			if (joined == nil) != d.UseSessionStartForMissingJoin {
				return ErrSource
			}
			if joined == nil {
				at := g.Session.StartsAt
				joined = &at
				r.TimestampFallbacks++
			}
			if !projectionDate(*joined) || e.ActivatedAt == nil || joined.Before(*e.ActivatedAt) || e.CompletedAt != nil && joined.After(*e.CompletedAt) || e.DisqualifiedAt != nil && !joined.Before(*e.DisqualifiedAt) || e.CancelledAt != nil && !joined.Before(*e.CancelledAt) {
				return ErrSource
			}
			at := joined.UTC()
			a := academy.AttendanceRecord{ID: academy.AttendanceRecordID(learningID(c.Config, "session_attendance", d.SourceID, "academy.attendance_records")), SessionID: g.Session.ID, EnrollmentID: e.ID, CourseID: e.CourseID, UserID: e.UserID, FirstJoinedAt: at, LastJoinedAt: at, CreatedAt: at, UpdatedAt: at}
			g.Attendance = append(g.Attendance, academy.LegacyAttendanceEvidence{SourceID: d.SourceID, Record: a})
			add("session_attendance", d.SourceID, "academy.attendance_records", string(a.ID), false)
		}
		journal := migration.NewImportJournal(tx)
		intent := migration.ImportIntent{RunID: c.RunID, Scope: LearningSessionScope, Digest: v.digest, SourceRows: int64(n), BatchSize: max(1, n)}
		progress := migration.ImportProgress{}
		if mode == "apply" {
			progress, err = journal.Start(ctx, intent)
		} else if mode == "reconcile" {
			progress, err = journal.Inspect(ctx, intent)
		}
		if err != nil {
			return journalError(err)
		}
		if progress.Processed != 0 && !progress.Completed || mode == "reconcile" && !progress.Completed || progress.Completed && progress.Processed != int64(n) {
			return ErrConflict
		}
		for _, m := range mappings {
			stored, err := registry.Lookup(ctx, m.Key)
			if progress.Completed {
				if err != nil || stored.LegacyIDMappingRequest != m {
					return ErrConflict
				}
			} else if err == nil {
				return ErrConflict
			} else if !errors.Is(err, migration.ErrLegacyIDMappingNotFound) {
				return ErrUnavailable
			}
		}
		for _, d := range c.Sessions {
			g := graphs[d.SourceID]
			if g == nil {
				continue
			}
			if g.Validate() != nil {
				return ErrSource
			}
			r.Recordings += len(g.Recordings)
			r.Attendance += len(g.Attendance)
			if progress.Completed {
				matches, err := academy.InspectLegacySession(ctx, tx, *g)
				if err != nil || !matches {
					return ErrConflict
				}
				r.Compared++
				continue
			}
			var exists bool
			if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.class_sessions WHERE id=$1::uuid)`, g.Session.ID).Scan(&exists) != nil {
				return ErrUnavailable
			}
			if exists {
				return ErrConflict
			}
			if mode == "apply" {
				if err := academy.ImportLegacySession(ctx, tx, *g); err != nil {
					return ErrConflict
				}
				matches, err := academy.InspectLegacySession(ctx, tx, *g)
				if err != nil || !matches {
					return ErrConflict
				}
			}
		}
		if mode == "apply" && !progress.Completed {
			for _, m := range mappings {
				if _, err := registry.Resolve(ctx, m); err != nil {
					return ErrConflict
				}
			}
		}
		var count int
		if tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid`, c.RunID).Scan(&count) != nil {
			return ErrUnavailable
		}
		if mode == "validate" && count != 0 || mode != "validate" && count != len(mappings) {
			return ErrConflict
		}
		if mode == "apply" && !progress.Completed {
			if _, err := journal.Advance(ctx, c.RunID, progress, int64(n), 0); err != nil {
				return journalError(err)
			}
			if err := journal.Complete(ctx, c.RunID); err != nil {
				return journalError(err)
			}
			r.Imported = n
			r.TargetWritten = true
			r.Status = "learning_sessions_imported"
		} else if progress.Completed {
			r.Status = "learning_sessions_reconciled"
			r.HistoricalTargetMatches = true
		}
		return check()
	})
	if err != nil {
		return blocked, safeError(ctx, err)
	}
	return r, nil
}

func learningPrerequisite(ctx context.Context, tx database.Transaction, registry *migration.LegacyIDRepository, table, source, target, scope string) (string, error) {
	m, err := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: table, SourceID: source, TargetEntity: target})
	if err != nil {
		return "", ErrTarget
	}
	var ok bool
	if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shared.import_runs r JOIN shared.import_completions c ON c.run_id=r.id WHERE r.id=$1::uuid AND r.scope=$2)`, m.CreatedByRunID, scope).Scan(&ok) != nil || !ok {
		return "", ErrTarget
	}
	return m.TargetID, nil
}

func learningActor(ctx context.Context, tx database.Transaction, registry *migration.LegacyIDRepository, a *LearningActorEvidence) error {
	if a == nil {
		return ErrConfig
	}
	id, err := learningPrerequisite(ctx, tx, registry, a.SourceTable, a.SourceID, "auth.users", IdentityScope)
	if err != nil || id != a.UserID {
		return ErrTarget
	}
	imported, _, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(id))
	if err != nil || !imported {
		return ErrTarget
	}
	return nil
}
