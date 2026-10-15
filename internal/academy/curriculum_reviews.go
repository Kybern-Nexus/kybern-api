package academy

import "context"

type CurriculumReviewPage struct {
	Items  []CurriculumReview
	Total  int
	Limit  int
	Offset int
}

type curriculumReviewReader interface {
	ListCurriculumReviewPage(context.Context, CurriculumVersionID, int, int) (CurriculumReviewPage, error)
}

// ListVersionReviews uses the same exact-course authorization as private curriculum content.
func (service *CurriculumContentService) ListVersionReviews(ctx context.Context, actorID UserID, versionID CurriculumVersionID, limit, offset int) (CurriculumReviewPage, error) {
	if err := service.available(); err != nil {
		return CurriculumReviewPage{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return CurriculumReviewPage{}, err
	}
	if err := validateCurriculumVersionID(versionID); err != nil {
		return CurriculumReviewPage{}, err
	}
	if limit < 1 || limit > 100 || offset < 0 || offset > 1_000_000 {
		return CurriculumReviewPage{}, invalidField("pagination", "invalid limit or offset")
	}
	version, err := service.store.FindCurriculumVersion(ctx, versionID)
	if err != nil {
		return CurriculumReviewPage{}, service.storeFailure("find curriculum version", err)
	}
	if err := service.authorizeVersionRead(ctx, actorID, version); err != nil {
		return CurriculumReviewPage{}, err
	}
	reader, ok := service.store.(curriculumReviewReader)
	if !ok {
		return CurriculumReviewPage{}, ErrCurriculumContentUnavailable
	}
	page, err := reader.ListCurriculumReviewPage(ctx, versionID, limit, offset)
	if err != nil {
		return CurriculumReviewPage{}, service.storeFailure("list curriculum reviews", err)
	}
	return page, nil
}

func (store *PostgreSQLCurriculumContentStore) ListCurriculumReviewPage(ctx context.Context, versionID CurriculumVersionID, limit, offset int) (CurriculumReviewPage, error) {
	if err := store.available(); err != nil {
		return CurriculumReviewPage{}, err
	}
	if err := validateCurriculumVersionID(versionID); err != nil {
		return CurriculumReviewPage{}, err
	}
	if limit < 1 || limit > 100 || offset < 0 || offset > 1_000_000 {
		return CurriculumReviewPage{}, invalidField("pagination", "invalid limit or offset")
	}
	page := CurriculumReviewPage{Items: make([]CurriculumReview, 0), Limit: limit, Offset: offset}
	if err := store.db.QueryRow(ctx, `SELECT COUNT(*) FROM academy.curriculum_reviews WHERE curriculum_version_id = $1::uuid`, versionID).Scan(&page.Total); err != nil {
		return CurriculumReviewPage{}, mapAcademyReadError("count curriculum reviews", err)
	}
	rows, err := store.db.Query(ctx, `SELECT `+curriculumReviewProjection+` FROM academy.curriculum_reviews WHERE curriculum_version_id = $1::uuid ORDER BY decided_at DESC, id DESC LIMIT $2 OFFSET $3`, versionID, limit, offset)
	if err != nil {
		return CurriculumReviewPage{}, mapAcademyReadError("list curriculum reviews", err)
	}
	defer rows.Close()
	for rows.Next() {
		review, err := scanCurriculumReview(rows)
		if err != nil {
			return CurriculumReviewPage{}, mapAcademyReadError("scan curriculum review", err)
		}
		page.Items = append(page.Items, review)
	}
	if err := rows.Err(); err != nil {
		return CurriculumReviewPage{}, mapAcademyReadError("iterate curriculum reviews", err)
	}
	return page, nil
}
