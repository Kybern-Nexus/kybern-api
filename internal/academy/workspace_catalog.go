package academy

import (
	"context"
	"time"
)

// Workspace discovery is separate from the public admissions catalogue. An
// instructor sees only courses with an assignment effective at the read time.
type WorkspaceCatalogStore interface {
	ListWorkspaceCurricula(context.Context, CourseID, int, int, time.Time) (PublicCatalogPage[CurriculumVersion], error)
	ListWorkspaceCohorts(context.Context, *UserID, int, int, time.Time) (PublicCatalogPage[Cohort], error)
	ListWorkspaceCourses(context.Context, CohortID, *UserID, int, int, time.Time) (PublicCatalogPage[Course], error)
}

func (service *AdministrationService) WorkspaceCurricula(ctx context.Context, actor UserID, courseID CourseID, limit, offset int) (PublicCatalogPage[CurriculumVersion], error) {
	if err := service.available(); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, err
	}
	if err := validateUserID("actor_id", actor); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, err
	}
	reviewer, err := service.authorizer.HasPermission(ctx, actor, PermissionCurriculumReview)
	if err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, ErrAdministrationUnavailable
	}
	at := service.clock.Now().UTC()
	if !reviewer {
		if err := service.requirePermission(ctx, actor, PermissionCurriculumManage); err != nil {
			return PublicCatalogPage[CurriculumVersion]{}, err
		}
		assignment, err := service.store.FindActiveInstructorAssignment(ctx, courseID, actor, at)
		if err != nil || !assignment.CanManage(courseID, actor, at) {
			return PublicCatalogPage[CurriculumVersion]{}, ErrAdministrationForbidden
		}
	}
	store, ok := service.store.(WorkspaceCatalogStore)
	if !ok {
		return PublicCatalogPage[CurriculumVersion]{}, ErrAdministrationUnavailable
	}
	return store.ListWorkspaceCurricula(ctx, courseID, limit, offset, at)
}

func (store *PostgreSQLAdministrationStore) ListWorkspaceCurricula(ctx context.Context, courseID CourseID, limit, offset int, at time.Time) (PublicCatalogPage[CurriculumVersion], error) {
	if err := store.available(); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, err
	}
	if err := validateCatalogPage(limit, offset, at); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, err
	}
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.curriculum_versions WHERE course_id=$1::uuid`, courseID).Scan(&total); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, mapAcademyReadError("count workspace curricula", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+curriculumVersionProjection+` FROM academy.curriculum_versions WHERE course_id=$1::uuid ORDER BY version_number DESC,id LIMIT $2 OFFSET $3`, courseID, limit, offset)
	if err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, mapAcademyReadError("list workspace curricula", err)
	}
	defer rows.Close()
	items := make([]CurriculumVersion, 0, limit)
	for rows.Next() {
		item, err := scanCurriculumVersion(rows)
		if err != nil {
			return PublicCatalogPage[CurriculumVersion]{}, mapAcademyReadError("scan workspace curriculum", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return PublicCatalogPage[CurriculumVersion]{}, mapAcademyReadError("iterate workspace curricula", err)
	}
	return PublicCatalogPage[CurriculumVersion]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *AdministrationService) WorkspaceCohorts(ctx context.Context, actor UserID, teaching bool, limit, offset int) (PublicCatalogPage[Cohort], error) {
	store, instructor, err := service.workspaceAccess(ctx, actor, teaching, PermissionCohortAdminister)
	if err != nil {
		return PublicCatalogPage[Cohort]{}, err
	}
	return store.ListWorkspaceCohorts(ctx, instructor, limit, offset, service.clock.Now().UTC())
}

func (service *AdministrationService) WorkspaceCourses(ctx context.Context, actor UserID, cohort CohortID, teaching bool, limit, offset int) (PublicCatalogPage[Course], error) {
	store, instructor, err := service.workspaceAccess(ctx, actor, teaching, PermissionCourseAdminister)
	if err != nil {
		return PublicCatalogPage[Course]{}, err
	}
	return store.ListWorkspaceCourses(ctx, cohort, instructor, limit, offset, service.clock.Now().UTC())
}

func (service *AdministrationService) workspaceAccess(ctx context.Context, actor UserID, teaching bool, permission string) (WorkspaceCatalogStore, *UserID, error) {
	if err := service.available(); err != nil {
		return nil, nil, err
	}
	var instructor *UserID
	if teaching {
		permission = PermissionCurriculumManage
		instructor = &actor
	}
	if err := service.requirePermission(ctx, actor, permission); err != nil {
		return nil, nil, err
	}
	store, ok := service.store.(WorkspaceCatalogStore)
	if !ok {
		return nil, nil, ErrAdministrationUnavailable
	}
	return store, instructor, nil
}

const activeWorkspaceAssignment = `EXISTS (
	SELECT 1 FROM academy.course_instructor_assignments assignment
	WHERE assignment.course_id = courses.id AND assignment.instructor_user_id = $1::uuid
	AND assignment.assigned_at <= $2 AND (assignment.revoked_at IS NULL OR assignment.revoked_at > $2)
)`

func (store *PostgreSQLAdministrationStore) ListWorkspaceCohorts(ctx context.Context, instructor *UserID, limit, offset int, at time.Time) (PublicCatalogPage[Cohort], error) {
	if err := store.available(); err != nil {
		return PublicCatalogPage[Cohort]{}, err
	}
	if err := validateCatalogPage(limit, offset, at); err != nil {
		return PublicCatalogPage[Cohort]{}, err
	}
	where := "TRUE"
	args := []any{}
	if instructor != nil {
		if err := validateUserID("instructor_id", *instructor); err != nil {
			return PublicCatalogPage[Cohort]{}, err
		}
		where = `EXISTS (SELECT 1 FROM academy.courses WHERE courses.cohort_id = cohorts.id AND ` + activeWorkspaceAssignment + `)`
		args = append(args, *instructor, at)
	}
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.cohorts WHERE `+where, args...).Scan(&total); err != nil {
		return PublicCatalogPage[Cohort]{}, mapAcademyReadError("count workspace cohorts", err)
	}
	pageSQL := ` LIMIT $1 OFFSET $2`
	if instructor != nil {
		pageSQL = ` LIMIT $3 OFFSET $4`
	}
	args = append(args, limit, offset)
	rows, err := store.db.Query(ctx, `SELECT `+cohortProjection+` FROM academy.cohorts WHERE `+where+` ORDER BY starts_at, id`+pageSQL, args...)
	if err != nil {
		return PublicCatalogPage[Cohort]{}, mapAcademyReadError("list workspace cohorts", err)
	}
	defer rows.Close()
	items := make([]Cohort, 0, limit)
	for rows.Next() {
		item, err := scanCohort(rows)
		if err != nil {
			return PublicCatalogPage[Cohort]{}, mapAcademyReadError("scan workspace cohort", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return PublicCatalogPage[Cohort]{}, mapAcademyReadError("iterate workspace cohorts", err)
	}
	return PublicCatalogPage[Cohort]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (store *PostgreSQLAdministrationStore) ListWorkspaceCourses(ctx context.Context, cohort CohortID, instructor *UserID, limit, offset int, at time.Time) (PublicCatalogPage[Course], error) {
	if err := store.available(); err != nil {
		return PublicCatalogPage[Course]{}, err
	}
	if err := validateCohortID(cohort); err != nil {
		return PublicCatalogPage[Course]{}, err
	}
	if err := validateCatalogPage(limit, offset, at); err != nil {
		return PublicCatalogPage[Course]{}, err
	}
	where := `cohort_id = $1::uuid`
	args := []any{cohort}
	pageSQL := ` LIMIT $2 OFFSET $3`
	if instructor != nil {
		if err := validateUserID("instructor_id", *instructor); err != nil {
			return PublicCatalogPage[Course]{}, err
		}
		where = activeWorkspaceAssignment + ` AND cohort_id = $3::uuid`
		args = []any{*instructor, at, cohort}
		pageSQL = ` LIMIT $4 OFFSET $5`
	}
	var total int
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.courses WHERE `+where, args...).Scan(&total); err != nil {
		return PublicCatalogPage[Course]{}, mapAcademyReadError("count workspace courses", err)
	}
	args = append(args, limit, offset)
	rows, err := store.db.Query(ctx, `SELECT `+courseProjection+` FROM academy.courses WHERE `+where+` ORDER BY name, id`+pageSQL, args...)
	if err != nil {
		return PublicCatalogPage[Course]{}, mapAcademyReadError("list workspace courses", err)
	}
	defer rows.Close()
	items := make([]Course, 0, limit)
	for rows.Next() {
		item, err := scanCourse(rows)
		if err != nil {
			return PublicCatalogPage[Course]{}, mapAcademyReadError("scan workspace course", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return PublicCatalogPage[Course]{}, mapAcademyReadError("iterate workspace courses", err)
	}
	return PublicCatalogPage[Course]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}
