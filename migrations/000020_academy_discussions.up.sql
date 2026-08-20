BEGIN;

CREATE TABLE academy.discussion_threads (
    id UUID PRIMARY KEY,
    course_id UUID NOT NULL REFERENCES academy.courses (id) ON DELETE RESTRICT,
    author_user_id UUID NOT NULL,
    category TEXT NOT NULL,
    status TEXT NOT NULL,
    current_revision_id UUID NOT NULL,
    revision_count INTEGER NOT NULL,
    reply_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    resolved_by_user_id UUID,
    resolved_at TIMESTAMPTZ,
    removed_by_user_id UUID,
    removal_reason TEXT NOT NULL DEFAULT '',
    removed_at TIMESTAMPTZ,
    CONSTRAINT discussion_threads_id_course_key UNIQUE (id, course_id),
    CONSTRAINT discussion_threads_category_check CHECK (category IN ('learning','question','debugging')),
    CONSTRAINT discussion_threads_status_check CHECK (status IN ('open','resolved','removed')),
    CONSTRAINT discussion_threads_revision_count_check CHECK (revision_count BETWEEN 1 AND 20),
    CONSTRAINT discussion_threads_reply_count_check CHECK (reply_count >= 0),
    CONSTRAINT discussion_threads_timeline_check CHECK (
        updated_at >= created_at
        AND ((status = 'resolved' AND resolved_at BETWEEN created_at AND updated_at AND resolved_by_user_id IS NOT NULL) OR (status <> 'resolved' AND resolved_at IS NULL AND resolved_by_user_id IS NULL))
        AND ((status = 'removed' AND removed_at BETWEEN created_at AND updated_at AND removed_by_user_id IS NOT NULL AND removal_reason = BTRIM(removal_reason) AND CHAR_LENGTH(removal_reason) BETWEEN 1 AND 500) OR (status <> 'removed' AND removed_at IS NULL AND removed_by_user_id IS NULL AND removal_reason = ''))
    )
);

CREATE INDEX idx_discussion_threads_course_activity ON academy.discussion_threads (course_id, updated_at DESC, id) WHERE status <> 'removed';
CREATE INDEX idx_discussion_threads_category_activity ON academy.discussion_threads (course_id, category, updated_at DESC, id) WHERE status <> 'removed';

CREATE TABLE academy.discussion_thread_revisions (
    id UUID PRIMARY KEY,
    thread_id UUID NOT NULL REFERENCES academy.discussion_threads (id) ON DELETE RESTRICT,
    revision_number INTEGER NOT NULL,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT discussion_thread_revisions_id_thread_key UNIQUE (id, thread_id),
    CONSTRAINT discussion_thread_revisions_thread_number_key UNIQUE (thread_id, revision_number),
    CONSTRAINT discussion_thread_revisions_number_check CHECK (revision_number BETWEEN 1 AND 20),
    CONSTRAINT discussion_thread_revisions_title_check CHECK (title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200),
    CONSTRAINT discussion_thread_revisions_content_check CHECK (content = BTRIM(content) AND CHAR_LENGTH(content) BETWEEN 1 AND 30000)
);

CREATE INDEX idx_discussion_thread_revisions_search ON academy.discussion_thread_revisions USING gin (to_tsvector('english', title || ' ' || content));

CREATE TABLE academy.discussion_replies (
    id UUID PRIMARY KEY,
    thread_id UUID NOT NULL,
    course_id UUID NOT NULL,
    author_user_id UUID NOT NULL,
    status TEXT NOT NULL,
    current_revision_id UUID NOT NULL,
    revision_count INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    removed_by_user_id UUID,
    removal_reason TEXT NOT NULL DEFAULT '',
    removed_at TIMESTAMPTZ,
    CONSTRAINT discussion_replies_id_course_key UNIQUE (id, course_id),
    CONSTRAINT discussion_replies_thread_course_fk FOREIGN KEY (thread_id, course_id) REFERENCES academy.discussion_threads (id, course_id) ON DELETE RESTRICT,
    CONSTRAINT discussion_replies_status_check CHECK (status IN ('open','removed')),
    CONSTRAINT discussion_replies_revision_count_check CHECK (revision_count BETWEEN 1 AND 20),
    CONSTRAINT discussion_replies_timeline_check CHECK (
        updated_at >= created_at
        AND ((status = 'removed' AND removed_at BETWEEN created_at AND updated_at AND removed_by_user_id IS NOT NULL AND removal_reason = BTRIM(removal_reason) AND CHAR_LENGTH(removal_reason) BETWEEN 1 AND 500) OR (status = 'open' AND removed_at IS NULL AND removed_by_user_id IS NULL AND removal_reason = ''))
    )
);

CREATE INDEX idx_discussion_replies_thread_activity ON academy.discussion_replies (thread_id, created_at, id) WHERE status <> 'removed';

CREATE TABLE academy.discussion_reply_revisions (
    id UUID PRIMARY KEY,
    reply_id UUID NOT NULL REFERENCES academy.discussion_replies (id) ON DELETE RESTRICT,
    revision_number INTEGER NOT NULL,
    content TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT discussion_reply_revisions_id_reply_key UNIQUE (id, reply_id),
    CONSTRAINT discussion_reply_revisions_reply_number_key UNIQUE (reply_id, revision_number),
    CONSTRAINT discussion_reply_revisions_number_check CHECK (revision_number BETWEEN 1 AND 20),
    CONSTRAINT discussion_reply_revisions_content_check CHECK (content = BTRIM(content) AND CHAR_LENGTH(content) BETWEEN 1 AND 30000)
);

ALTER TABLE academy.discussion_threads
    ADD CONSTRAINT discussion_threads_current_revision_fk FOREIGN KEY (current_revision_id, id) REFERENCES academy.discussion_thread_revisions (id, thread_id) ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE academy.discussion_replies
    ADD CONSTRAINT discussion_replies_current_revision_fk FOREIGN KEY (current_revision_id, id) REFERENCES academy.discussion_reply_revisions (id, reply_id) ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE academy.discussion_media (
    id UUID PRIMARY KEY,
    thread_revision_id UUID REFERENCES academy.discussion_thread_revisions (id) ON DELETE RESTRICT,
    reply_revision_id UUID REFERENCES academy.discussion_reply_revisions (id) ON DELETE RESTRICT,
    position INTEGER NOT NULL,
    owner_user_id UUID NOT NULL,
    object_key TEXT NOT NULL,
    filename TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    sha256 TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT discussion_media_revision_position_key UNIQUE NULLS NOT DISTINCT (thread_revision_id, reply_revision_id, position),
    CONSTRAINT discussion_media_revision_check CHECK ((thread_revision_id IS NOT NULL)::int + (reply_revision_id IS NOT NULL)::int = 1),
    CONSTRAINT discussion_media_position_check CHECK (position BETWEEN 1 AND 5),
    CONSTRAINT discussion_media_object_key_check CHECK (object_key = BTRIM(object_key) AND CHAR_LENGTH(object_key) BETWEEN 1 AND 1024 AND object_key !~ '(^/|\\|(^|/)\.\.(/|$))'),
    CONSTRAINT discussion_media_filename_check CHECK (filename = BTRIM(filename) AND CHAR_LENGTH(filename) BETWEEN 1 AND 255 AND filename !~ '[/\\]'),
    CONSTRAINT discussion_media_content_type_check CHECK (content_type = LOWER(BTRIM(content_type)) AND CHAR_LENGTH(content_type) BETWEEN 3 AND 127 AND POSITION('/' IN content_type) > 1),
    CONSTRAINT discussion_media_size_check CHECK (size_bytes BETWEEN 1 AND 26214400),
    CONSTRAINT discussion_media_sha256_check CHECK (sha256 ~ '^[a-f0-9]{64}$')
);

CREATE TABLE academy.discussion_mentions (
    id UUID PRIMARY KEY,
    thread_revision_id UUID REFERENCES academy.discussion_thread_revisions (id) ON DELETE RESTRICT,
    reply_revision_id UUID REFERENCES academy.discussion_reply_revisions (id) ON DELETE RESTRICT,
    target_user_id UUID NOT NULL,
    mentioned_by_user_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT discussion_mentions_revision_target_key UNIQUE NULLS NOT DISTINCT (thread_revision_id, reply_revision_id, target_user_id),
    CONSTRAINT discussion_mentions_revision_check CHECK ((thread_revision_id IS NOT NULL)::int + (reply_revision_id IS NOT NULL)::int = 1),
    CONSTRAINT discussion_mentions_self_check CHECK (target_user_id <> mentioned_by_user_id)
);

CREATE INDEX idx_discussion_mentions_target ON academy.discussion_mentions (target_user_id, created_at DESC, id);

CREATE TABLE academy.discussion_reactions (
    id UUID PRIMARY KEY,
    entity_type TEXT NOT NULL,
    entity_id UUID NOT NULL,
    course_id UUID NOT NULL REFERENCES academy.courses (id) ON DELETE RESTRICT,
    user_id UUID NOT NULL,
    reaction_type TEXT NOT NULL,
    active BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    removed_at TIMESTAMPTZ,
    CONSTRAINT discussion_reactions_actor_key UNIQUE (entity_type, entity_id, user_id, reaction_type),
    CONSTRAINT discussion_reactions_entity_type_check CHECK (entity_type IN ('thread','reply')),
    CONSTRAINT discussion_reactions_type_check CHECK (reaction_type IN ('like','helpful','insightful','celebrate')),
    CONSTRAINT discussion_reactions_timeline_check CHECK (updated_at >= created_at AND ((active AND removed_at IS NULL) OR (NOT active AND removed_at BETWEEN created_at AND updated_at)))
);

CREATE INDEX idx_discussion_reactions_active_entity ON academy.discussion_reactions (entity_type, entity_id, reaction_type) WHERE active;

CREATE TABLE academy.discussion_reply_endorsements (
    id UUID PRIMARY KEY,
    reply_id UUID NOT NULL,
    course_id UUID NOT NULL,
    endorsed_by_user_id UUID NOT NULL,
    endorsed_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT discussion_reply_endorsements_reply_key UNIQUE (reply_id),
    CONSTRAINT discussion_reply_endorsements_reply_course_fk FOREIGN KEY (reply_id, course_id) REFERENCES academy.discussion_replies (id, course_id) ON DELETE RESTRICT
);

CREATE FUNCTION academy.enforce_discussion_current_revision() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'discussion_threads' THEN
        IF NOT EXISTS (SELECT 1 FROM academy.discussion_thread_revisions revision WHERE revision.id=NEW.current_revision_id AND revision.thread_id=NEW.id AND revision.revision_number=NEW.revision_count) THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_threads_current_revision_check', MESSAGE='thread current revision must match its revision count';
        END IF;
    ELSE
        IF NOT EXISTS (SELECT 1 FROM academy.discussion_reply_revisions revision WHERE revision.id=NEW.current_revision_id AND revision.reply_id=NEW.id AND revision.revision_number=NEW.revision_count) THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_replies_current_revision_check', MESSAGE='reply current revision must match its revision count';
        END IF;
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER discussion_threads_current_revision_check AFTER INSERT OR UPDATE OF current_revision_id,revision_count ON academy.discussion_threads DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_discussion_current_revision();
CREATE CONSTRAINT TRIGGER discussion_replies_current_revision_check AFTER INSERT OR UPDATE OF current_revision_id,revision_count ON academy.discussion_replies DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_discussion_current_revision();

CREATE FUNCTION academy.enforce_discussion_thread_update() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id<>OLD.id OR NEW.course_id<>OLD.course_id OR NEW.author_user_id<>OLD.author_user_id OR NEW.created_at<>OLD.created_at OR NEW.updated_at<=OLD.updated_at THEN
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_threads_identity_check', MESSAGE='thread identity is immutable and update time must advance';
    END IF;
    IF NEW.current_revision_id<>OLD.current_revision_id THEN
        IF NEW.revision_count<>OLD.revision_count+1 OR NEW.status<>OLD.status OR NEW.reply_count<>OLD.reply_count THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_threads_revision_update_check', MESSAGE='thread edit must append one revision without changing state';
        END IF;
    ELSIF NEW.reply_count<>OLD.reply_count THEN
        IF NEW.reply_count<>OLD.reply_count+1 OR NEW.status<>OLD.status OR NEW.revision_count<>OLD.revision_count THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_threads_reply_count_check', MESSAGE='reply creation must increment the count once';
        END IF;
    ELSIF NEW.status<>OLD.status THEN
        IF NOT ((OLD.status='open' AND NEW.status IN ('resolved','removed')) OR (OLD.status='resolved' AND NEW.status='removed')) OR NEW.revision_count<>OLD.revision_count OR NEW.reply_count<>OLD.reply_count THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_threads_status_transition_check', MESSAGE='invalid thread status transition';
        END IF;
    ELSE
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_threads_update_reason_check', MESSAGE='thread update requires an edit, reply, resolve, or removal';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER discussion_threads_update_check BEFORE UPDATE ON academy.discussion_threads FOR EACH ROW EXECUTE FUNCTION academy.enforce_discussion_thread_update();

CREATE FUNCTION academy.enforce_discussion_reply_update() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id<>OLD.id OR NEW.thread_id<>OLD.thread_id OR NEW.course_id<>OLD.course_id OR NEW.author_user_id<>OLD.author_user_id OR NEW.created_at<>OLD.created_at OR NEW.updated_at<=OLD.updated_at THEN
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_replies_identity_check', MESSAGE='reply identity is immutable and update time must advance';
    END IF;
    IF NEW.current_revision_id<>OLD.current_revision_id THEN
        IF NEW.revision_count<>OLD.revision_count+1 OR NEW.status<>OLD.status THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_replies_revision_update_check', MESSAGE='reply edit must append one revision';
        END IF;
    ELSIF NEW.status<>OLD.status THEN
        IF OLD.status<>'open' OR NEW.status<>'removed' OR NEW.revision_count<>OLD.revision_count THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_replies_status_transition_check', MESSAGE='invalid reply status transition';
        END IF;
    ELSE
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_replies_update_reason_check', MESSAGE='reply update requires an edit or removal';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER discussion_replies_update_check BEFORE UPDATE ON academy.discussion_replies FOR EACH ROW EXECUTE FUNCTION academy.enforce_discussion_reply_update();

CREATE FUNCTION academy.enforce_discussion_artifact_scope() RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE scoped_course UUID; scoped_author UUID;
BEGIN
    IF NEW.thread_revision_id IS NOT NULL THEN
        SELECT thread.course_id,thread.author_user_id INTO scoped_course,scoped_author FROM academy.discussion_thread_revisions revision JOIN academy.discussion_threads thread ON thread.id=revision.thread_id WHERE revision.id=NEW.thread_revision_id;
    ELSE
        SELECT reply.course_id,reply.author_user_id INTO scoped_course,scoped_author FROM academy.discussion_reply_revisions revision JOIN academy.discussion_replies reply ON reply.id=revision.reply_id WHERE revision.id=NEW.reply_revision_id;
    END IF;
    IF scoped_course IS NULL THEN
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_artifact_scope_check', MESSAGE='discussion artifact requires an existing revision';
    END IF;
    IF TG_TABLE_NAME='discussion_media' THEN
        IF NEW.owner_user_id<>scoped_author OR NEW.object_key NOT LIKE 'discussions/' || NEW.owner_user_id::text || '/%' THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_media_owner_check', MESSAGE='media object key must belong to the author';
        END IF;
    ELSIF TG_TABLE_NAME='discussion_mentions' THEN
        IF NEW.mentioned_by_user_id<>scoped_author THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_mentions_author_check', MESSAGE='mention actor must own the revision';
        END IF;
        IF NOT EXISTS (
            SELECT 1 FROM auth.users target WHERE target.id=NEW.target_user_id AND target.status='active' AND (
                EXISTS (SELECT 1 FROM academy.enrollments enrollment WHERE enrollment.course_id=scoped_course AND enrollment.user_id=NEW.target_user_id AND enrollment.status IN ('active','completed'))
                OR EXISTS (SELECT 1 FROM academy.course_instructor_assignments assignment WHERE assignment.course_id=scoped_course AND assignment.instructor_user_id=NEW.target_user_id AND assignment.assigned_at<=NEW.created_at AND (assignment.revoked_at IS NULL OR assignment.revoked_at>NEW.created_at))
            )
        ) THEN
            RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_mentions_participant_check', MESSAGE='mentioned user must participate in the exact course';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER discussion_media_scope_check BEFORE INSERT ON academy.discussion_media FOR EACH ROW EXECUTE FUNCTION academy.enforce_discussion_artifact_scope();
CREATE TRIGGER discussion_mentions_scope_check BEFORE INSERT ON academy.discussion_mentions FOR EACH ROW EXECUTE FUNCTION academy.enforce_discussion_artifact_scope();

CREATE FUNCTION academy.enforce_discussion_reaction() RETURNS TRIGGER LANGUAGE plpgsql AS $$
DECLARE scoped_course UUID;
BEGIN
    IF NEW.entity_type='thread' THEN SELECT course_id INTO scoped_course FROM academy.discussion_threads WHERE id=NEW.entity_id AND status<>'removed';
    ELSE SELECT course_id INTO scoped_course FROM academy.discussion_replies WHERE id=NEW.entity_id AND status<>'removed'; END IF;
    IF scoped_course IS NULL OR scoped_course<>NEW.course_id THEN
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_reactions_entity_check', MESSAGE='reaction entity must exist in the exact course';
    END IF;
    IF TG_OP='UPDATE' AND (NEW.id<>OLD.id OR NEW.entity_type<>OLD.entity_type OR NEW.entity_id<>OLD.entity_id OR NEW.course_id<>OLD.course_id OR NEW.user_id<>OLD.user_id OR NEW.reaction_type<>OLD.reaction_type OR NEW.created_at<>OLD.created_at OR NEW.updated_at<=OLD.updated_at OR NEW.active=OLD.active) THEN
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_reactions_update_check', MESSAGE='reaction identity is immutable and state changes must advance time';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER discussion_reactions_state_check BEFORE INSERT OR UPDATE ON academy.discussion_reactions FOR EACH ROW EXECUTE FUNCTION academy.enforce_discussion_reaction();

CREATE FUNCTION academy.prevent_discussion_history_mutation() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='discussion_history_immutable_check', MESSAGE='discussion history is immutable';
END;
$$;

CREATE TRIGGER discussion_threads_delete_check BEFORE DELETE ON academy.discussion_threads FOR EACH ROW EXECUTE FUNCTION academy.prevent_discussion_history_mutation();
CREATE TRIGGER discussion_replies_delete_check BEFORE DELETE ON academy.discussion_replies FOR EACH ROW EXECUTE FUNCTION academy.prevent_discussion_history_mutation();
CREATE TRIGGER discussion_thread_revisions_immutable_check BEFORE UPDATE OR DELETE ON academy.discussion_thread_revisions FOR EACH ROW EXECUTE FUNCTION academy.prevent_discussion_history_mutation();
CREATE TRIGGER discussion_reply_revisions_immutable_check BEFORE UPDATE OR DELETE ON academy.discussion_reply_revisions FOR EACH ROW EXECUTE FUNCTION academy.prevent_discussion_history_mutation();
CREATE TRIGGER discussion_media_immutable_check BEFORE UPDATE OR DELETE ON academy.discussion_media FOR EACH ROW EXECUTE FUNCTION academy.prevent_discussion_history_mutation();
CREATE TRIGGER discussion_mentions_immutable_check BEFORE UPDATE OR DELETE ON academy.discussion_mentions FOR EACH ROW EXECUTE FUNCTION academy.prevent_discussion_history_mutation();
CREATE TRIGGER discussion_endorsements_immutable_check BEFORE UPDATE OR DELETE ON academy.discussion_reply_endorsements FOR EACH ROW EXECUTE FUNCTION academy.prevent_discussion_history_mutation();

COMMIT;
