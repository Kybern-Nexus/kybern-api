ALTER TABLE academy.courses ADD COLUMN applications_open boolean NOT NULL DEFAULT false;
-- Preserve the eligibility of existing published courses; cohort windows still apply.
UPDATE academy.courses SET applications_open = true WHERE status = 'published' AND tuition_amount_minor > 0 AND EXISTS (SELECT 1 FROM academy.cohorts h WHERE h.id = courses.cohort_id AND h.status = 'accepting_applications');
ALTER TABLE academy.courses ADD CONSTRAINT academy_course_admissions_published CHECK (NOT applications_open OR (status = 'published' AND tuition_amount_minor > 0));
