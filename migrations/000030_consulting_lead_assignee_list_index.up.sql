BEGIN;

DROP INDEX consulting.idx_consulting_leads_assignee_updated;

CREATE INDEX idx_consulting_leads_assignee_submitted
    ON consulting.leads (assigned_to_user_id, submitted_at DESC, id DESC);

COMMIT;
