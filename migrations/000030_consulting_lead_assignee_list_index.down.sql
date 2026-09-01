BEGIN;

DROP INDEX consulting.idx_consulting_leads_assignee_submitted;

CREATE INDEX idx_consulting_leads_assignee_updated
    ON consulting.leads (assigned_to_user_id, updated_at DESC, id);

COMMIT;
