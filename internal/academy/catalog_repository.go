package academy

import (
	"context"
	"fmt"
	"time"
)

type PublicCatalogPage[T any] struct {
	Items  []T
	Total  int
	Limit  int
	Offset int
}

func (store *PostgreSQLAdministrationStore) ListPublicCohorts(ctx context.Context, limit, offset int, at time.Time) (PublicCatalogPage[Cohort], error) {
	if err := store.available(); err != nil {
		return PublicCatalogPage[Cohort]{}, err
	}
	if err := validateCatalogPage(limit, offset, at); err != nil {
		return PublicCatalogPage[Cohort]{}, err
	}
	var total int
	if err := store.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM academy.cohorts
		WHERE status = 'accepting_applications'
		  AND applications_open_at <= $1 AND applications_close_at > $1`, at).Scan(&total); err != nil {
		return PublicCatalogPage[Cohort]{}, mapAcademyReadError("count public academy cohorts", err)
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+cohortProjection+` FROM academy.cohorts
		WHERE status = 'accepting_applications'
		  AND applications_open_at <= $1 AND applications_close_at > $1
		ORDER BY starts_at, id LIMIT $2 OFFSET $3`, at, limit, offset)
	if err != nil {
		return PublicCatalogPage[Cohort]{}, mapAcademyReadError("list public academy cohorts", err)
	}
	defer rows.Close()
	items := make([]Cohort, 0, limit)
	for rows.Next() {
		item, scanErr := scanCohort(rows)
		if scanErr != nil {
			return PublicCatalogPage[Cohort]{}, mapAcademyReadError("scan public academy cohort", scanErr)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return PublicCatalogPage[Cohort]{}, mapAcademyReadError("iterate public academy cohorts", err)
	}
	return PublicCatalogPage[Cohort]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (store *PostgreSQLAdministrationStore) ListPublicCourses(ctx context.Context, cohortID CohortID, limit, offset int, at time.Time) (PublicCatalogPage[Course], error) {
	if err := store.available(); err != nil {
		return PublicCatalogPage[Course]{}, err
	}
	if err := validateCohortID(cohortID); err != nil {
		return PublicCatalogPage[Course]{}, err
	}
	if err := validateCatalogPage(limit, offset, at); err != nil {
		return PublicCatalogPage[Course]{}, err
	}
	var total int
	if err := store.db.QueryRow(ctx, `
		SELECT COUNT(*) FROM academy.courses
		WHERE cohort_id = $1::uuid AND status = 'published'
		  AND tuition_amount_minor > 0
		  AND EXISTS (
		      SELECT 1 FROM academy.cohorts cohort
		      WHERE cohort.id = courses.cohort_id
		        AND cohort.status = 'accepting_applications'
		        AND cohort.applications_open_at <= $2
		        AND cohort.applications_close_at > $2
		  )`, cohortID, at).Scan(&total); err != nil {
		return PublicCatalogPage[Course]{}, mapAcademyReadError("count public academy courses", err)
	}
	rows, err := store.db.Query(ctx, `
		SELECT `+courseProjection+` FROM academy.courses
		WHERE cohort_id = $1::uuid AND status = 'published'
		  AND tuition_amount_minor > 0
		  AND EXISTS (
		      SELECT 1 FROM academy.cohorts cohort
		      WHERE cohort.id = courses.cohort_id
		        AND cohort.status = 'accepting_applications'
		        AND cohort.applications_open_at <= $2
		        AND cohort.applications_close_at > $2
		  )
		ORDER BY name, id LIMIT $3 OFFSET $4`, cohortID, at, limit, offset)
	if err != nil {
		return PublicCatalogPage[Course]{}, mapAcademyReadError("list public academy courses", err)
	}
	defer rows.Close()
	items := make([]Course, 0, limit)
	for rows.Next() {
		item, scanErr := scanCourse(rows)
		if scanErr != nil {
			return PublicCatalogPage[Course]{}, mapAcademyReadError("scan public academy course", scanErr)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return PublicCatalogPage[Course]{}, mapAcademyReadError("iterate public academy courses", err)
	}
	return PublicCatalogPage[Course]{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func validateCatalogPage(limit, offset int, at time.Time) error {
	if limit < 1 || limit > 100 {
		return invalidField("limit", "must be between 1 and 100")
	}
	if offset < 0 || offset > 1_000_000 {
		return invalidField("offset", "must be between 0 and 1000000")
	}
	if at.IsZero() {
		return fmt.Errorf("%w: catalog time is required", ErrAdministrationUnavailable)
	}
	return nil
}
