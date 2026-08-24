BEGIN;

DROP TABLE IF EXISTS academy.alumni_profiles;
DROP FUNCTION IF EXISTS academy.prevent_alumni_profile_delete();
DROP TABLE IF EXISTS academy.graduations;
DROP FUNCTION IF EXISTS academy.enforce_graduation_approval();
DROP TABLE IF EXISTS academy.capstone_reviews;
DROP FUNCTION IF EXISTS academy.enforce_capstone_review_chronology();
ALTER TABLE IF EXISTS academy.capstones DROP CONSTRAINT IF EXISTS capstones_current_revision_fk;
DROP TABLE IF EXISTS academy.capstone_revisions;
DROP TABLE IF EXISTS academy.capstones;

DELETE FROM academy.notifications WHERE kind IN ('capstone_reviewed','graduation_approved');

ALTER TABLE academy.notifications
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_type_check;
ALTER TABLE academy.notifications
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
        'enrollment_activated','instructor_assigned','curriculum_reviewed',
        'session_scheduled','session_rescheduled','session_cancelled','recording_published',
        'assignment_created','assignment_graded','lab_published','lab_reviewed','lab_winner',
        'discussion_reply','discussion_mention','discussion_reaction','discussion_endorsement'
    )),
    ADD CONSTRAINT notifications_subject_type_check CHECK (subject_type IN (
        'enrollment','course','curriculum_version','session','assignment','assignment_submission',
        'lab','lab_submission','discussion_thread'
    ));

DELETE FROM auth.permissions WHERE permission_key = 'academy.graduation.manage';

COMMIT;
