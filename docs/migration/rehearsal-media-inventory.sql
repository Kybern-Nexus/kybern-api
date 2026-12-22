\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '10s';
DO $$
BEGIN
    IF current_database() !~ '^kybern_test_v1_rehearsal_[a-z0-9]+$'
       OR (SELECT count(*) FROM public.schema_migrations) <> 1
       OR NOT EXISTS (SELECT 1 FROM public.schema_migrations WHERE version=32 AND NOT dirty) THEN
        RAISE EXCEPTION 'requires an isolated clean V1 rehearsal database';
    END IF;
END $$;

-- Aggregate references, not distinct objects. Do not emit keys, URLs, IDs or
-- contents. These classifications are review queues, not validation of URLs,
-- bucket membership, file bytes, ownership or publication rights.
WITH json_sources(family, entries) AS (
    SELECT 'thread_media', media_urls FROM public.threads
    UNION ALL SELECT 'reply_media', media_urls FROM public.replies
    UNION ALL SELECT 'curriculum_material', materials::jsonb FROM public.cohort_weeks
), refs(family, queue) AS (
    SELECT 'assignment_file',
           CASE WHEN NULLIF(btrim(k.ref), '') IS NULL THEN 'invalid_reference'
                ELSE 'private_object_evidence_required' END
    FROM public.assignments a CROSS JOIN LATERAL unnest(a.submission_file_keys) k(ref)
    UNION ALL
    SELECT 'learner_avatar', 'restricted_archive_review'
    FROM public.students WHERE NULLIF(btrim(avatar_s3_key), '') IS NOT NULL
    UNION ALL
    SELECT 'session_recording',
           CASE WHEN visibility_status IS DISTINCT FROM 'published' THEN 'restricted_recording'
                ELSE 'published_recording_link_review' END
    FROM public.class_sessions WHERE NULLIF(btrim(recording_url), '') IS NOT NULL
    UNION ALL
    SELECT 'week_recording', 'session_mapping_and_visibility_review'
    FROM public.cohort_weeks WHERE NULLIF(btrim(recording_url), '') IS NOT NULL
    UNION ALL
    SELECT 'public_profile_avatar', 'public_link_review'
    FROM public.profile WHERE NULLIF(btrim(avatar_url), '') IS NOT NULL
    UNION ALL
    SELECT 'capstone_diagram', 'capstone_visibility_and_link_review'
    FROM public.capstone_projects WHERE NULLIF(btrim(architecture_diagram_url), '') IS NOT NULL
    UNION ALL
    SELECT family, 'invalid_container'
    FROM json_sources WHERE jsonb_typeof(entries) <> 'array'
    UNION ALL
    SELECT family, CASE
        WHEN family = 'curriculum_material' THEN
            CASE WHEN jsonb_typeof(e.entry->'url') = 'string' AND NULLIF(btrim(e.entry->>'url'), '') IS NOT NULL
                 THEN 'curriculum_link_review' ELSE 'invalid_reference' END
        WHEN jsonb_typeof(e.entry) <> 'string' OR NULLIF(btrim(e.entry #>> '{}'), '') IS NULL
            THEN 'invalid_reference'
        WHEN e.entry #>> '{}' ~* '^https?://' THEN 'discussion_link_review'
        ELSE 'discussion_object_review'
    END
    FROM json_sources
    CROSS JOIN LATERAL jsonb_array_elements(
        CASE WHEN jsonb_typeof(entries) = 'array' THEN entries ELSE '[]'::jsonb END
    ) e(entry)
)
SELECT family, queue, count(*) AS references_or_findings
FROM refs GROUP BY family, queue ORDER BY family, queue;
COMMIT;
