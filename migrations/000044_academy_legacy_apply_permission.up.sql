BEGIN;
INSERT INTO auth.permissions(permission_key,name,description)
VALUES('academy.legacy_enrollment.apply','Apply reviewed legacy Academy enrollments',
       'Authorize separately signed Academy and Billing enrollment migration rehearsals; no role grants or production cutover.');
-- Deliberately grant this permission to no role. Assignment is an explicit
-- operator decision, separate from catalogue, enrollment and Identity review.
COMMIT;
