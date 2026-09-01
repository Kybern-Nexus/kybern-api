BEGIN;

INSERT INTO auth.permissions (id, permission_key, name, description, created_at, updated_at)
VALUES (
    '00000000-0000-4000-8000-000000000029'::uuid,
    'consulting.lead.manage',
    'Manage consulting leads',
    'Reads private consulting enquiries and manages their assignment, notes, and lifecycle.',
    TIMESTAMPTZ '2026-09-01 00:00:00+00',
    TIMESTAMPTZ '2026-09-01 00:00:00+00'
);

ALTER TABLE consulting.leads
    DROP CONSTRAINT consulting_leads_status_check,
    ADD COLUMN assigned_to_user_id UUID,
    ADD COLUMN assigned_at TIMESTAMPTZ,
    ADD COLUMN closed_at TIMESTAMPTZ,
    ADD CONSTRAINT consulting_leads_status_check CHECK (
        status IN ('new', 'contacted', 'qualified', 'proposal_sent', 'won', 'lost', 'spam')
    ),
    ADD CONSTRAINT consulting_leads_assignment_check CHECK (
        (assigned_to_user_id IS NULL AND assigned_at IS NULL)
        OR (assigned_to_user_id IS NOT NULL AND assigned_at IS NOT NULL AND assigned_at >= submitted_at)
    ),
    ADD CONSTRAINT consulting_leads_closure_check CHECK (
        (status IN ('won', 'lost', 'spam') AND closed_at IS NOT NULL AND closed_at >= submitted_at)
        OR (status NOT IN ('won', 'lost', 'spam') AND closed_at IS NULL)
    );

CREATE INDEX idx_consulting_leads_assignee_updated
    ON consulting.leads (assigned_to_user_id, updated_at DESC, id);

CREATE TABLE consulting.lead_status_history (
    id UUID PRIMARY KEY,
    lead_id UUID NOT NULL REFERENCES consulting.leads (id) ON DELETE RESTRICT,
    from_status TEXT NOT NULL,
    to_status TEXT NOT NULL,
    actor_user_id UUID NOT NULL,
    reason TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT consulting_lead_status_history_transition_check CHECK (
        from_status IN ('new', 'contacted', 'qualified', 'proposal_sent', 'won', 'lost', 'spam')
        AND to_status IN ('new', 'contacted', 'qualified', 'proposal_sent', 'won', 'lost', 'spam')
        AND from_status <> to_status
    ),
    CONSTRAINT consulting_lead_status_history_reason_check CHECK (
        reason = BTRIM(reason) AND CHAR_LENGTH(reason) BETWEEN 1 AND 1000
    )
);

CREATE INDEX idx_consulting_lead_status_history_lead
    ON consulting.lead_status_history (lead_id, created_at, id);

CREATE TABLE consulting.lead_assignment_history (
    id UUID PRIMARY KEY,
    lead_id UUID NOT NULL REFERENCES consulting.leads (id) ON DELETE RESTRICT,
    from_user_id UUID,
    to_user_id UUID,
    actor_user_id UUID NOT NULL,
    reason TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT consulting_lead_assignment_history_change_check CHECK (
        from_user_id IS DISTINCT FROM to_user_id
    ),
    CONSTRAINT consulting_lead_assignment_history_reason_check CHECK (
        reason = BTRIM(reason) AND CHAR_LENGTH(reason) BETWEEN 1 AND 1000
    )
);

CREATE INDEX idx_consulting_lead_assignment_history_lead
    ON consulting.lead_assignment_history (lead_id, created_at, id);

CREATE TABLE consulting.lead_notes (
    id UUID PRIMARY KEY,
    lead_id UUID NOT NULL REFERENCES consulting.leads (id) ON DELETE RESTRICT,
    author_user_id UUID NOT NULL,
    body TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT consulting_lead_notes_body_check CHECK (
        body = BTRIM(body) AND CHAR_LENGTH(body) BETWEEN 1 AND 5000
    )
);

CREATE INDEX idx_consulting_lead_notes_lead
    ON consulting.lead_notes (lead_id, created_at, id);

CREATE FUNCTION consulting.prevent_lead_activity_mutation() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'consulting lead activity is append-only'
        USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER consulting_lead_status_history_immutable
BEFORE UPDATE OR DELETE ON consulting.lead_status_history
FOR EACH ROW EXECUTE FUNCTION consulting.prevent_lead_activity_mutation();

CREATE TRIGGER consulting_lead_assignment_history_immutable
BEFORE UPDATE OR DELETE ON consulting.lead_assignment_history
FOR EACH ROW EXECUTE FUNCTION consulting.prevent_lead_activity_mutation();

CREATE TRIGGER consulting_lead_notes_immutable
BEFORE UPDATE OR DELETE ON consulting.lead_notes
FOR EACH ROW EXECUTE FUNCTION consulting.prevent_lead_activity_mutation();

COMMIT;
