BEGIN;

DROP TRIGGER IF EXISTS discussion_endorsements_immutable_check ON academy.discussion_reply_endorsements;
DROP TRIGGER IF EXISTS discussion_mentions_immutable_check ON academy.discussion_mentions;
DROP TRIGGER IF EXISTS discussion_media_immutable_check ON academy.discussion_media;
DROP TRIGGER IF EXISTS discussion_reply_revisions_immutable_check ON academy.discussion_reply_revisions;
DROP TRIGGER IF EXISTS discussion_thread_revisions_immutable_check ON academy.discussion_thread_revisions;
DROP TRIGGER IF EXISTS discussion_replies_delete_check ON academy.discussion_replies;
DROP TRIGGER IF EXISTS discussion_threads_delete_check ON academy.discussion_threads;
DROP FUNCTION IF EXISTS academy.prevent_discussion_history_mutation();

DROP TRIGGER IF EXISTS discussion_reactions_state_check ON academy.discussion_reactions;
DROP FUNCTION IF EXISTS academy.enforce_discussion_reaction();
DROP TRIGGER IF EXISTS discussion_mentions_scope_check ON academy.discussion_mentions;
DROP TRIGGER IF EXISTS discussion_media_scope_check ON academy.discussion_media;
DROP FUNCTION IF EXISTS academy.enforce_discussion_artifact_scope();
DROP TRIGGER IF EXISTS discussion_replies_update_check ON academy.discussion_replies;
DROP FUNCTION IF EXISTS academy.enforce_discussion_reply_update();
DROP TRIGGER IF EXISTS discussion_threads_update_check ON academy.discussion_threads;
DROP FUNCTION IF EXISTS academy.enforce_discussion_thread_update();
DROP TRIGGER IF EXISTS discussion_replies_current_revision_check ON academy.discussion_replies;
DROP TRIGGER IF EXISTS discussion_threads_current_revision_check ON academy.discussion_threads;
DROP FUNCTION IF EXISTS academy.enforce_discussion_current_revision();

DROP TABLE academy.discussion_reply_endorsements;
DROP TABLE academy.discussion_reactions;
DROP TABLE academy.discussion_mentions;
DROP TABLE academy.discussion_media;
ALTER TABLE academy.discussion_replies DROP CONSTRAINT discussion_replies_current_revision_fk;
ALTER TABLE academy.discussion_threads DROP CONSTRAINT discussion_threads_current_revision_fk;
DROP TABLE academy.discussion_reply_revisions;
DROP TABLE academy.discussion_replies;
DROP TABLE academy.discussion_thread_revisions;
DROP TABLE academy.discussion_threads;

COMMIT;
