BEGIN;

DROP TRIGGER IF EXISTS consulting_lead_notes_immutable ON consulting.lead_notes;
DROP TRIGGER IF EXISTS consulting_lead_assignment_history_immutable ON consulting.lead_assignment_history;
DROP TRIGGER IF EXISTS consulting_lead_status_history_immutable ON consulting.lead_status_history;
DROP FUNCTION IF EXISTS consulting.prevent_lead_activity_mutation();

DROP TABLE IF EXISTS consulting.lead_notes;
DROP TABLE IF EXISTS consulting.lead_assignment_history;
DROP TABLE IF EXISTS consulting.lead_status_history;

DROP INDEX IF EXISTS consulting.idx_consulting_leads_assignee_updated;

UPDATE consulting.leads
SET status = 'new', closed_at = NULL
WHERE status <> 'new' OR closed_at IS NOT NULL;

ALTER TABLE consulting.leads
    DROP CONSTRAINT IF EXISTS consulting_leads_closure_check,
    DROP CONSTRAINT IF EXISTS consulting_leads_assignment_check,
    DROP CONSTRAINT consulting_leads_status_check,
    DROP COLUMN IF EXISTS closed_at,
    DROP COLUMN IF EXISTS assigned_at,
    DROP COLUMN IF EXISTS assigned_to_user_id,
    ADD CONSTRAINT consulting_leads_status_check CHECK (status = 'new');

DELETE FROM auth.permissions WHERE permission_key = 'consulting.lead.manage';

COMMIT;
