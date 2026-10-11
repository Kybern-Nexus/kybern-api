BEGIN;
DO $$ BEGIN IF EXISTS(SELECT 1 FROM auth.account_profiles) THEN RAISE EXCEPTION 'saved account profiles require an explicit preservation plan before downgrade'; END IF; END $$;
DROP TABLE auth.account_profiles;
COMMIT;
