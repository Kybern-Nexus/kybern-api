BEGIN;

INSERT INTO auth.permissions (id, permission_key, name, description, created_at, updated_at)
VALUES (
    '00000000-0000-4000-8000-000000000026'::uuid,
    'content.manage',
    'Manage public content',
    'Creates and maintains the public profile and project metadata.',
    TIMESTAMPTZ '2026-08-25 00:00:00+00',
    TIMESTAMPTZ '2026-08-25 00:00:00+00'
);

CREATE TABLE content.public_profiles (
    id UUID PRIMARY KEY,
    singleton_key BOOLEAN NOT NULL DEFAULT TRUE UNIQUE,
    bio TEXT NOT NULL,
    avatar_url TEXT NOT NULL DEFAULT '',
    public_email TEXT NOT NULL DEFAULT '',
    phone TEXT NOT NULL DEFAULT '',
    whatsapp_number TEXT NOT NULL DEFAULT '',
    location TEXT NOT NULL DEFAULT '',
    github_url TEXT NOT NULL DEFAULT '',
    linkedin_url TEXT NOT NULL DEFAULT '',
    twitter_url TEXT NOT NULL DEFAULT '',
    created_by_user_id UUID NOT NULL,
    updated_by_user_id UUID NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT public_profiles_singleton_check CHECK (singleton_key),
    CONSTRAINT public_profiles_bio_check CHECK (bio = BTRIM(bio) AND CHAR_LENGTH(bio) BETWEEN 1 AND 10000),
    CONSTRAINT public_profiles_contact_check CHECK (
        avatar_url = BTRIM(avatar_url) AND CHAR_LENGTH(avatar_url) <= 2048
        AND public_email = LOWER(BTRIM(public_email)) AND CHAR_LENGTH(public_email) <= 320
        AND phone = BTRIM(phone) AND CHAR_LENGTH(phone) <= 50
        AND whatsapp_number = BTRIM(whatsapp_number) AND CHAR_LENGTH(whatsapp_number) <= 50
        AND location = BTRIM(location) AND CHAR_LENGTH(location) <= 255
    ),
    CONSTRAINT public_profiles_urls_check CHECK (
        (avatar_url = '' OR avatar_url ~ '^https://')
        AND (github_url = '' OR github_url ~ '^https://')
        AND (linkedin_url = '' OR linkedin_url ~ '^https://')
        AND (twitter_url = '' OR twitter_url ~ '^https://')
    ),
    CONSTRAINT public_profiles_version_check CHECK (version > 0),
    CONSTRAINT public_profiles_timeline_check CHECK (updated_at >= created_at)
);

CREATE TABLE content.profile_experiences (
    id UUID PRIMARY KEY,
    profile_id UUID NOT NULL REFERENCES content.public_profiles (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    role TEXT NOT NULL,
    company TEXT NOT NULL,
    started_on DATE NOT NULL,
    ended_on DATE,
    is_current BOOLEAN NOT NULL,
    work_type TEXT NOT NULL DEFAULT '',
    location_type TEXT NOT NULL DEFAULT '',
    location TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    CONSTRAINT profile_experiences_position_key UNIQUE (profile_id, position),
    CONSTRAINT profile_experiences_content_check CHECK (
        position >= 0
        AND role = BTRIM(role) AND CHAR_LENGTH(role) BETWEEN 1 AND 160
        AND company = BTRIM(company) AND CHAR_LENGTH(company) BETWEEN 1 AND 160
        AND work_type = BTRIM(work_type) AND CHAR_LENGTH(work_type) <= 80
        AND location_type = BTRIM(location_type) AND CHAR_LENGTH(location_type) <= 80
        AND location = BTRIM(location) AND CHAR_LENGTH(location) <= 160
        AND description = BTRIM(description) AND CHAR_LENGTH(description) <= 5000
    ),
    CONSTRAINT profile_experiences_dates_check CHECK (
        (is_current AND ended_on IS NULL)
        OR (NOT is_current AND ended_on IS NOT NULL AND ended_on >= started_on)
    )
);

CREATE TABLE content.profile_education (
    id UUID PRIMARY KEY,
    profile_id UUID NOT NULL REFERENCES content.public_profiles (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    degree TEXT NOT NULL,
    institution TEXT NOT NULL,
    started_on DATE NOT NULL,
    ended_on DATE,
    program_type TEXT NOT NULL DEFAULT '',
    CONSTRAINT profile_education_position_key UNIQUE (profile_id, position),
    CONSTRAINT profile_education_content_check CHECK (
        position >= 0
        AND degree = BTRIM(degree) AND CHAR_LENGTH(degree) BETWEEN 1 AND 200
        AND institution = BTRIM(institution) AND CHAR_LENGTH(institution) BETWEEN 1 AND 200
        AND program_type = BTRIM(program_type) AND CHAR_LENGTH(program_type) <= 100
        AND (ended_on IS NULL OR ended_on >= started_on)
    )
);

CREATE TABLE content.profile_certifications (
    id UUID PRIMARY KEY,
    profile_id UUID NOT NULL REFERENCES content.public_profiles (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    name TEXT NOT NULL,
    issued_year SMALLINT NOT NULL,
    CONSTRAINT profile_certifications_position_key UNIQUE (profile_id, position),
    CONSTRAINT profile_certifications_content_check CHECK (
        position >= 0
        AND name = BTRIM(name) AND CHAR_LENGTH(name) BETWEEN 1 AND 200
        AND issued_year BETWEEN 1900 AND 2200
    )
);

CREATE TABLE content.profile_skills (
    id UUID PRIMARY KEY,
    profile_id UUID NOT NULL REFERENCES content.public_profiles (id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    name TEXT NOT NULL,
    CONSTRAINT profile_skills_position_key UNIQUE (profile_id, position),
    CONSTRAINT profile_skills_name_key UNIQUE (profile_id, name),
    CONSTRAINT profile_skills_content_check CHECK (
        position >= 0 AND name = BTRIM(name) AND CHAR_LENGTH(name) BETWEEN 1 AND 100
    )
);

CREATE TABLE content.projects (
    id UUID PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    title TEXT NOT NULL,
    summary TEXT NOT NULL,
    description TEXT NOT NULL,
    tags TEXT[] NOT NULL,
    repository_url TEXT NOT NULL DEFAULT '',
    case_study_url TEXT NOT NULL DEFAULT '',
    live_url TEXT NOT NULL DEFAULT '',
    cover_image_url TEXT NOT NULL DEFAULT '',
    display_order INTEGER NOT NULL DEFAULT 0,
    featured BOOLEAN NOT NULL DEFAULT FALSE,
    status TEXT NOT NULL,
    created_by_user_id UUID NOT NULL,
    updated_by_user_id UUID NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    published_at TIMESTAMPTZ,
    unpublished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT projects_slug_check CHECK (slug ~ '^[a-z0-9]+(?:-[a-z0-9]+)*$' AND CHAR_LENGTH(slug) BETWEEN 2 AND 160),
    CONSTRAINT projects_content_check CHECK (
        title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200
        AND summary = BTRIM(summary) AND CHAR_LENGTH(summary) BETWEEN 1 AND 500
        AND description = BTRIM(description) AND CHAR_LENGTH(description) BETWEEN 1 AND 30000
        AND CARDINALITY(tags) BETWEEN 1 AND 20
        AND display_order BETWEEN 0 AND 1000000
    ),
    CONSTRAINT projects_urls_check CHECK (
        repository_url = BTRIM(repository_url) AND CHAR_LENGTH(repository_url) <= 2048
        AND case_study_url = BTRIM(case_study_url) AND CHAR_LENGTH(case_study_url) <= 2048
        AND live_url = BTRIM(live_url) AND CHAR_LENGTH(live_url) <= 2048
        AND cover_image_url = BTRIM(cover_image_url) AND CHAR_LENGTH(cover_image_url) <= 2048
        AND (repository_url = '' OR repository_url ~ '^https://')
        AND (case_study_url = '' OR case_study_url ~ '^https://')
        AND (live_url = '' OR live_url ~ '^https://')
        AND (cover_image_url = '' OR cover_image_url ~ '^https://')
    ),
    CONSTRAINT projects_status_check CHECK (status IN ('draft', 'published', 'unpublished')),
    CONSTRAINT projects_version_check CHECK (version > 0),
    CONSTRAINT projects_timeline_check CHECK (
        updated_at >= created_at
        AND (published_at IS NULL OR published_at BETWEEN created_at AND updated_at)
        AND (unpublished_at IS NULL OR unpublished_at BETWEEN created_at AND updated_at)
        AND (
            (status = 'draft' AND published_at IS NULL AND unpublished_at IS NULL)
            OR (status = 'published' AND published_at IS NOT NULL AND unpublished_at IS NULL)
            OR (status = 'unpublished' AND published_at IS NOT NULL AND unpublished_at IS NOT NULL AND unpublished_at >= published_at)
        )
    )
);

CREATE INDEX idx_content_projects_public
    ON content.projects (featured DESC, display_order, published_at DESC, id)
    WHERE status = 'published';
CREATE INDEX idx_content_projects_admin
    ON content.projects (status, updated_at DESC, id);

CREATE FUNCTION content.prevent_project_delete() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'content projects are durable; unpublish instead'
        USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER content_projects_prevent_delete
BEFORE DELETE ON content.projects
FOR EACH ROW EXECUTE FUNCTION content.prevent_project_delete();

COMMIT;
