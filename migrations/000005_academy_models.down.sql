BEGIN;

DROP TRIGGER IF EXISTS curriculum_reviews_immutable_check
    ON academy.curriculum_reviews;
DROP FUNCTION IF EXISTS academy.prevent_curriculum_review_mutation();

DROP TRIGGER IF EXISTS applications_accepted_enrollment_check
    ON academy.applications;
DROP TRIGGER IF EXISTS enrollments_accepted_application_check
    ON academy.enrollments;
DROP FUNCTION IF EXISTS academy.enforce_accepted_enrollment_application();

DROP TRIGGER IF EXISTS courses_curriculum_integrity_check
    ON academy.courses;
DROP TRIGGER IF EXISTS curriculum_reviews_integrity_check
    ON academy.curriculum_reviews;
DROP TRIGGER IF EXISTS curriculum_versions_integrity_check
    ON academy.curriculum_versions;
DROP FUNCTION IF EXISTS academy.enforce_curriculum_integrity();

DROP TRIGGER IF EXISTS course_assignments_active_lead_check
    ON academy.course_instructor_assignments;
DROP TRIGGER IF EXISTS courses_active_lead_check
    ON academy.courses;
DROP FUNCTION IF EXISTS academy.enforce_active_course_lead();

DROP TABLE IF EXISTS academy.enrollments;
DROP TABLE IF EXISTS academy.applications;

ALTER TABLE academy.courses
    DROP CONSTRAINT IF EXISTS courses_published_curriculum_fk;
ALTER TABLE academy.curriculum_versions
    DROP CONSTRAINT IF EXISTS curriculum_versions_latest_review_fk;
ALTER TABLE academy.courses
    DROP CONSTRAINT IF EXISTS courses_lead_instructor_assignment_fk;

DROP TABLE IF EXISTS academy.curriculum_reviews;
DROP TABLE IF EXISTS academy.curriculum_versions;
DROP TABLE IF EXISTS academy.course_instructor_assignments;
DROP TABLE IF EXISTS academy.courses;
DROP TABLE IF EXISTS academy.cohorts;

COMMIT;
