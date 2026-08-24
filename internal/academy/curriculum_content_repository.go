package academy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const AcademyCurriculumContentReplacedEventType = "academy.curriculum.content_replaced.v1"

type PostgreSQLCurriculumContentStore struct {
	db             AdministrationDatabase
	administration *PostgreSQLAdministrationStore
}

func NewPostgreSQLCurriculumContentStore(db AdministrationDatabase) *PostgreSQLCurriculumContentStore {
	return &PostgreSQLCurriculumContentStore{
		db: db, administration: NewPostgreSQLAdministrationStore(db),
	}
}

func NewPostgreSQLCurriculumContentService(
	db AdministrationDatabase,
	authorizer AdministrationAuthorizer,
) (*CurriculumContentService, error) {
	if db == nil {
		return nil, ErrCurriculumContentUnavailable
	}
	return NewCurriculumContentService(
		NewPostgreSQLCurriculumContentStore(db), authorizer,
		randomAcademyIDGenerator{}, utcAdministrationClock{},
	)
}

func (store *PostgreSQLCurriculumContentStore) FindCourse(ctx context.Context, id CourseID) (Course, error) {
	if err := store.available(); err != nil {
		return Course{}, err
	}
	return store.administration.FindCourse(ctx, id)
}

func (store *PostgreSQLCurriculumContentStore) FindCurriculumVersion(
	ctx context.Context,
	id CurriculumVersionID,
) (CurriculumVersion, error) {
	if err := store.available(); err != nil {
		return CurriculumVersion{}, err
	}
	return store.administration.FindCurriculumVersion(ctx, id)
}

func (store *PostgreSQLCurriculumContentStore) FindActiveInstructorAssignment(
	ctx context.Context,
	courseID CourseID,
	userID UserID,
	at time.Time,
) (CourseInstructorAssignment, error) {
	if err := store.available(); err != nil {
		return CourseInstructorAssignment{}, err
	}
	return store.administration.FindActiveInstructorAssignment(ctx, courseID, userID, at)
}

func (store *PostgreSQLCurriculumContentStore) FindCurriculumContent(
	ctx context.Context,
	versionID CurriculumVersionID,
) (CurriculumContent, error) {
	if err := store.available(); err != nil {
		return CurriculumContent{}, err
	}
	if err := validateCurriculumVersionID(versionID); err != nil {
		return CurriculumContent{}, err
	}
	content, err := findCurriculumContent(ctx, store.db, versionID)
	if err != nil {
		return CurriculumContent{}, mapAcademyReadError("find academy curriculum content", err)
	}
	return content, nil
}

func (store *PostgreSQLCurriculumContentStore) ReplaceCurriculumContent(
	ctx context.Context,
	version CurriculumVersion,
	content CurriculumContent,
	expectedUpdatedAt time.Time,
	actorID UserID,
) (CurriculumVersion, CurriculumContent, error) {
	if err := store.available(); err != nil {
		return CurriculumVersion{}, CurriculumContent{}, err
	}
	if err := version.Validate(); err != nil {
		return CurriculumVersion{}, CurriculumContent{}, err
	}
	if err := content.Validate(); err != nil {
		return CurriculumVersion{}, CurriculumContent{}, err
	}
	if content.CurriculumVersionID != version.ID || actorID != version.CreatedByUserID {
		return CurriculumVersion{}, CurriculumContent{}, invalidField("curriculum_content", "must belong to the actor's curriculum version")
	}
	if err := validateAdministrationUpdate(content.UpdatedAt, expectedUpdatedAt); err != nil {
		return CurriculumVersion{}, CurriculumContent{}, err
	}

	var storedVersion CurriculumVersion
	var storedContent CurriculumContent
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		locked, lockErr := lockEditableCurriculumVersion(ctx, tx, version.ID, expectedUpdatedAt)
		if lockErr != nil {
			return lockErr
		}
		if locked.CreatedByUserID != actorID || locked.CourseID != version.CourseID {
			return ErrCurriculumContentForbidden
		}
		active, assignmentErr := hasActiveInstructorAssignment(
			ctx, tx, locked.CourseID, actorID, content.UpdatedAt,
		)
		if assignmentErr != nil {
			return assignmentErr
		}
		if !active {
			return ErrCurriculumContentForbidden
		}
		if _, deleteErr := tx.Exec(ctx, `
			DELETE FROM academy.curriculum_weeks
			WHERE curriculum_version_id = $1::uuid`, version.ID); deleteErr != nil {
			return deleteErr
		}
		if insertErr := insertCurriculumContent(ctx, tx, content); insertErr != nil {
			return insertErr
		}
		var updateErr error
		storedVersion, updateErr = scanCurriculumVersion(tx.QueryRow(ctx, `
			UPDATE academy.curriculum_versions
			SET updated_at = $2
			WHERE id = $1::uuid AND updated_at = $3
			RETURNING `+curriculumVersionProjection,
			version.ID, content.UpdatedAt, expectedUpdatedAt,
		))
		if errors.Is(updateErr, pgx.ErrNoRows) {
			return ErrConcurrentAdministrationUpdate
		}
		if updateErr != nil {
			return updateErr
		}
		storedContent = content
		return enqueueAcademyAdministrationEvent(ctx, tx, administrationEvent{
			Type: AcademyCurriculumContentReplacedEventType, Subject: string(version.ID),
			OccurredAt: content.UpdatedAt,
			Payload: administrationEventPayload{
				Operation: "curriculum_content_replaced", ActorID: actorID,
				CourseID: &version.CourseID, CurriculumVersionID: &version.ID,
				WeekCount: len(content.Weeks), MaterialCount: curriculumMaterialCount(content),
			},
		})
	})
	if err != nil {
		return CurriculumVersion{}, CurriculumContent{}, mapAcademyWriteError("replace academy curriculum content", err)
	}
	return storedVersion, storedContent, nil
}

func hasActiveInstructorAssignment(
	ctx context.Context,
	db database.DBTX,
	courseID CourseID,
	userID UserID,
	at time.Time,
) (bool, error) {
	var exists bool
	if err := db.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM academy.course_instructor_assignments
		    WHERE course_id = $1::uuid
		      AND instructor_user_id = $2::uuid
		      AND assigned_at <= $3
		      AND (revoked_at IS NULL OR $3 < revoked_at)
		)`, courseID, userID, at).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

func (store *PostgreSQLCurriculumContentStore) HasActiveEnrollment(
	ctx context.Context,
	userID UserID,
	courseID CourseID,
) (bool, error) {
	if err := store.available(); err != nil {
		return false, err
	}
	if err := validateUserID("user_id", userID); err != nil {
		return false, err
	}
	if err := validateCourseID(courseID); err != nil {
		return false, err
	}
	var exists bool
	if err := store.db.QueryRow(ctx, `
		SELECT EXISTS (
		    SELECT 1
		    FROM academy.enrollments
		    WHERE user_id = $1::uuid
		      AND course_id = $2::uuid
		      AND status = 'active'
		      AND payment_lock_id IS NULL
		)`, userID, courseID).Scan(&exists); err != nil {
		return false, mapAcademyReadError("check active academy enrollment", err)
	}
	return exists, nil
}

func (store *PostgreSQLCurriculumContentStore) available() error {
	if store == nil || store.db == nil || store.administration == nil {
		return ErrAcademyRepositoryUnavailable
	}
	return nil
}

func lockEditableCurriculumVersion(
	ctx context.Context,
	tx database.Transaction,
	versionID CurriculumVersionID,
	expectedUpdatedAt time.Time,
) (CurriculumVersion, error) {
	version, err := scanCurriculumVersion(tx.QueryRow(ctx, `
		SELECT `+curriculumVersionProjection+`
		FROM academy.curriculum_versions
		WHERE id = $1::uuid AND updated_at = $2
		FOR UPDATE`, versionID, expectedUpdatedAt))
	if errors.Is(err, pgx.ErrNoRows) {
		return CurriculumVersion{}, ErrConcurrentAdministrationUpdate
	}
	if err != nil {
		return CurriculumVersion{}, err
	}
	if version.Status != CurriculumVersionStatusDraft && version.Status != CurriculumVersionStatusChangesRequested {
		return CurriculumVersion{}, ErrCurriculumContentConflict
	}
	return version, nil
}

func findCurriculumContent(
	ctx context.Context,
	db database.DBTX,
	versionID CurriculumVersionID,
) (CurriculumContent, error) {
	var updatedAt time.Time
	if err := db.QueryRow(ctx, `
		SELECT updated_at
		FROM academy.curriculum_versions
		WHERE id = $1::uuid`, versionID).Scan(&updatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CurriculumContent{}, ErrCurriculumVersionNotFound
		}
		return CurriculumContent{}, err
	}

	rows, err := db.Query(ctx, `
		SELECT
		    week.id::text, week.position, week.title, week.summary,
		    week.created_at, week.updated_at,
		    material.id::text, material.position, material.kind,
		    material.title, material.url, material.description,
		    material.created_at, material.updated_at
		FROM academy.curriculum_weeks AS week
		LEFT JOIN academy.curriculum_materials AS material
		  ON material.curriculum_week_id = week.id
		WHERE week.curriculum_version_id = $1::uuid
		ORDER BY week.position, material.position`, versionID)
	if err != nil {
		return CurriculumContent{}, err
	}
	defer rows.Close()

	weeks := make([]CurriculumWeek, 0)
	weekIndexes := make(map[string]int)
	for rows.Next() {
		var weekID string
		var weekPosition int
		var weekTitle, weekSummary string
		var weekCreatedAt, weekUpdatedAt time.Time
		var materialID, materialKind, materialTitle, materialURL, materialDescription *string
		var materialPosition *int
		var materialCreatedAt, materialUpdatedAt *time.Time
		if scanErr := rows.Scan(
			&weekID, &weekPosition, &weekTitle, &weekSummary,
			&weekCreatedAt, &weekUpdatedAt,
			&materialID, &materialPosition, &materialKind, &materialTitle,
			&materialURL, &materialDescription, &materialCreatedAt, &materialUpdatedAt,
		); scanErr != nil {
			return CurriculumContent{}, scanErr
		}
		index, seen := weekIndexes[weekID]
		if !seen {
			index = len(weeks)
			weekIndexes[weekID] = index
			weeks = append(weeks, CurriculumWeek{
				ID: CurriculumWeekID(weekID), CurriculumVersionID: versionID,
				Position: weekPosition, Title: weekTitle, Summary: weekSummary,
				Materials: []CurriculumMaterial{}, CreatedAt: weekCreatedAt, UpdatedAt: weekUpdatedAt,
			})
		}
		if materialID != nil {
			weeks[index].Materials = append(weeks[index].Materials, CurriculumMaterial{
				ID: CurriculumMaterialID(*materialID), WeekID: CurriculumWeekID(weekID),
				Position: *materialPosition, Kind: CurriculumMaterialKind(*materialKind),
				Title: *materialTitle, URL: *materialURL, Description: *materialDescription,
				CreatedAt: *materialCreatedAt, UpdatedAt: *materialUpdatedAt,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return CurriculumContent{}, err
	}
	content, err := NewCurriculumContent(versionID, weeks, updatedAt)
	if err != nil {
		return CurriculumContent{}, fmt.Errorf("decode academy curriculum content: %w", err)
	}
	return content, nil
}

func insertCurriculumContent(ctx context.Context, tx database.Transaction, content CurriculumContent) error {
	for _, week := range content.Weeks {
		if _, err := tx.Exec(ctx, `
			INSERT INTO academy.curriculum_weeks (
			    id, curriculum_version_id, position, title, summary, created_at, updated_at
			) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7)`,
			week.ID, week.CurriculumVersionID, week.Position, week.Title,
			week.Summary, week.CreatedAt, week.UpdatedAt,
		); err != nil {
			return err
		}
		for _, material := range week.Materials {
			if _, err := tx.Exec(ctx, `
				INSERT INTO academy.curriculum_materials (
				    id, curriculum_week_id, position, kind, title, url,
				    description, created_at, updated_at
				) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9)`,
				material.ID, material.WeekID, material.Position, material.Kind,
				material.Title, material.URL, material.Description,
				material.CreatedAt, material.UpdatedAt,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func curriculumMaterialCount(content CurriculumContent) int {
	count := 0
	for _, week := range content.Weeks {
		count += len(week.Materials)
	}
	return count
}
