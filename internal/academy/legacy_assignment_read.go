package academy

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5/pgtype"
)

type HistoricalAssignmentPage struct {
	Items  []HistoricalAssignment `json:"items"`
	Limit  int                    `json:"limit"`
	Offset int                    `json:"offset"`
}
type HistoricalAssignment struct {
	ID               string                      `json:"id"`
	CurriculumWeekID string                      `json:"curriculumWeekId"`
	WeekPosition     int                         `json:"weekPosition"`
	Title            string                      `json:"title"`
	Instructions     string                      `json:"instructions"`
	DueAt            time.Time                   `json:"dueAt"`
	SourceCutoverAt  time.Time                   `json:"sourceCutoverAt"`
	ReadOnly         bool                        `json:"readOnly"`
	Result           *HistoricalAssignmentResult `json:"result,omitempty"`
}
type HistoricalAssignmentResult struct {
	ID                         string                     `json:"id"`
	Status                     string                     `json:"status"`
	Score                      *int                       `json:"score"`
	Feedback                   *string                    `json:"feedback"`
	Comment                    *string                    `json:"comment"`
	RepositoryURL              string                     `json:"repositoryUrl,omitempty"`
	SubmittedAt                time.Time                  `json:"submittedAt"`
	Late                       bool                       `json:"late"`
	FilesStatus                string                     `json:"filesStatus"`
	HistoricalAttributionKnown bool                       `json:"historicalAttributionKnown"`
	Files                      []HistoricalAssignmentFile `json:"files"`
	expectedFiles              int
}

// Assignments is deliberately separate from live submission/grade services.
// Original results are never recalculated against a manufactured pass threshold.
func (s *LearningHistoryService) Assignments(ctx context.Context, actor UserID, enrollment EnrollmentID, limit, offset int) (HistoricalAssignmentPage, error) {
	page := HistoricalAssignmentPage{Items: []HistoricalAssignment{}, Limit: limit, Offset: offset}
	if validateUserID("actor_id", actor) != nil || validateEnrollmentID(enrollment) != nil || limit < 1 || limit > 100 || offset < 0 || offset > 100000 {
		return page, ErrInvalidModel
	}
	if s == nil || s.db == nil {
		return page, ErrAssignmentUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := s.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY`); err != nil {
			return err
		}
		var eligible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.enrollments WHERE id=$1::uuid AND user_id=$2::uuid AND status IN('active','completed') AND payment_lock_id IS NULL)`, enrollment, actor).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrEnrollmentNotFound
		}
		rows, err := tx.Query(ctx, `SELECT d.id::text,d.curriculum_week_id::text,w.position,d.source_record,d.cutover_at,a.id::text,a.source_record FROM academy.legacy_assignment_definitions d JOIN academy.curriculum_weeks w ON w.id=d.curriculum_week_id JOIN academy.enrollments e ON e.course_id=d.course_id LEFT JOIN academy.legacy_assignment_results a ON a.definition_id=d.id AND a.enrollment_id=e.id AND a.user_id=e.user_id WHERE e.id=$1::uuid AND e.user_id=$2::uuid ORDER BY w.position,d.id LIMIT $3 OFFSET $4`, enrollment, actor, limit, offset)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item HistoricalAssignment
			var definition, result []byte
			var resultID *string
			if err := rows.Scan(&item.ID, &item.CurriculumWeekID, &item.WeekPosition, &definition, &item.SourceCutoverAt, &resultID, &result); err != nil {
				return err
			}
			var d LegacyAssignmentDefinitionEvidence
			if json.Unmarshal(definition, &d) != nil || d.Title == nil || d.Instructions == nil || d.DueAt == nil {
				return ErrAssignmentUnavailable
			}
			item.Title, item.Instructions, item.DueAt, item.ReadOnly = *d.Title, *d.Instructions, *d.DueAt, true
			if resultID != nil {
				var evidence LegacyAssignmentResultEvidence
				if json.Unmarshal(result, &evidence) != nil || evidence.CreatedAt == nil || evidence.Status == nil {
					return ErrAssignmentUnavailable
				}
				r := &HistoricalAssignmentResult{ID: *resultID, Status: *evidence.Status, Feedback: evidence.Feedback, Comment: evidence.Comment, RepositoryURL: strings.TrimSpace(legacyValue(evidence.Repository)), SubmittedAt: *evidence.CreatedAt, Late: evidence.CreatedAt.After(*d.DueAt), FilesStatus: "none"}
				r.Files = []HistoricalAssignmentFile{}
				if evidence.Score != nil {
					n, err := strconv.Atoi(*evidence.Score)
					if err != nil {
						return ErrAssignmentUnavailable
					}
					r.Score = &n
				}
				if files := strings.TrimSpace(legacyValue(evidence.Files)); files != "" && files != "{}" {
					var keys []string
					if pgtype.NewMap().Scan(pgtype.TextArrayOID, pgtype.TextFormatCode, []byte(files), &keys) != nil {
						return ErrAssignmentUnavailable
					}
					r.expectedFiles = len(keys)
					r.FilesStatus = "not_migrated"
				}
				item.Result = r
			}
			page.Items = append(page.Items, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		ids := []string{}
		byID := map[string]*HistoricalAssignmentResult{}
		for _, item := range page.Items {
			if item.Result != nil {
				ids = append(ids, item.Result.ID)
				byID[item.Result.ID] = item.Result
			}
		}
		if len(ids) == 0 {
			return nil
		}
		files, err := tx.Query(ctx, `SELECT f.result_id::text,f.id::text,f.position,f.filename,f.content_type,f.size_bytes FROM academy.legacy_assignment_files f JOIN shared.import_completions c ON c.run_id=f.binding_run_id WHERE f.result_id=ANY($1::uuid[]) ORDER BY f.result_id,f.position`, ids)
		if err != nil {
			return err
		}
		defer files.Close()
		for files.Next() {
			var result string
			var f HistoricalAssignmentFile
			if err := files.Scan(&result, &f.ID, &f.Position, &f.Filename, &f.ContentType, &f.SizeBytes); err != nil {
				return err
			}
			f.DownloadPath = "/v1/academy/history/assignment-results/" + result + "/files/" + f.ID
			byID[result].Files = append(byID[result].Files, f)
		}
		if err := files.Err(); err != nil {
			return err
		}
		for _, result := range byID {
			if len(result.Files) > 0 {
				result.FilesStatus = "partially_migrated"
				if len(result.Files) == result.expectedFiles {
					result.FilesStatus = "verified"
				}
			}
		}
		return nil
	})
	if err != nil {
		if !errors.Is(err, ErrEnrollmentNotFound) {
			return HistoricalAssignmentPage{}, ErrAssignmentUnavailable
		}
		return HistoricalAssignmentPage{}, err
	}
	return page, nil
}
