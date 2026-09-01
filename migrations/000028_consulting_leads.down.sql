BEGIN;

DROP TRIGGER IF EXISTS consulting_leads_protect_intake ON consulting.leads;
DROP FUNCTION IF EXISTS consulting.protect_lead_intake();
DROP TABLE IF EXISTS consulting.leads;

COMMIT;
