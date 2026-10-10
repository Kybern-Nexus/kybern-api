BEGIN;
CREATE TABLE auth.account_profiles (
 user_id UUID PRIMARY KEY REFERENCES auth.users(id),
 first_name TEXT NOT NULL CHECK(first_name=btrim(first_name) AND char_length(first_name) BETWEEN 1 AND 100),
 last_name TEXT NOT NULL CHECK(last_name=btrim(last_name) AND char_length(last_name) BETWEEN 1 AND 100),
 display_name TEXT NOT NULL CHECK(display_name=btrim(display_name) AND char_length(display_name) BETWEEN 1 AND 160),
 version INTEGER NOT NULL CHECK(version>0),
 updated_at TIMESTAMPTZ NOT NULL
);
COMMIT;
