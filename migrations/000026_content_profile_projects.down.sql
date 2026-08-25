BEGIN;

DROP TRIGGER IF EXISTS content_projects_prevent_delete ON content.projects;
DROP FUNCTION IF EXISTS content.prevent_project_delete();
DROP TABLE IF EXISTS content.projects;
DROP TABLE IF EXISTS content.profile_skills;
DROP TABLE IF EXISTS content.profile_certifications;
DROP TABLE IF EXISTS content.profile_education;
DROP TABLE IF EXISTS content.profile_experiences;
DROP TABLE IF EXISTS content.public_profiles;

DELETE FROM auth.permissions WHERE permission_key = 'content.manage';

COMMIT;
