\set ON_ERROR_STOP on
BEGIN;
DO $$
BEGIN
    IF current_database() !~ '^kybern_test_v1_rehearsal_[a-z0-9]+$'
       OR NOT EXISTS (SELECT 1 FROM public.schema_migrations WHERE version=32 AND NOT dirty) THEN
        RAISE EXCEPTION 'requires an isolated clean V1 rehearsal database';
    END IF;
END $$;

-- Build from a disposable V1 schema, not from a production dump.
DO $$
DECLARE tables text;
BEGIN
    SELECT string_agg(format('%I.%I', schemaname, tablename), ', ' ORDER BY tablename)
      INTO tables FROM pg_tables WHERE schemaname='public' AND tablename<>'schema_migrations';
    EXECUTE 'TRUNCATE ' || tables || ' RESTART IDENTITY';
END $$;

INSERT INTO public.cohorts(id,name,status,created_at)
VALUES(1,'Synthetic Cohort','graduated','2026-01-01T00:00:00Z');
INSERT INTO public.users(id,username,email,password_hash,first_name,last_name,created_at,role,is_first_login)
VALUES(1,'fixture-instructor','fixture-instructor@example.test','disabled-fixture-credential','Synthetic','Instructor','2026-01-01T00:00:00Z','instructor',true);
INSERT INTO public.students(id,username,first_name,last_name,email,password_hash,cohort_id,status,created_at,is_manually_locked,avatar_s3_key)
VALUES('10000000-0000-4000-8000-000000000001','fixture-learner','Synthetic','Learner','fixture-learner@example.test','disabled-fixture-credential',1,'active','2026-01-02T00:00:00Z',false,'legacy/synthetic-learner-avatar.png');
INSERT INTO public.cohort_weeks(id,cohort_id,week_number,title,materials,transcript,created_at,updated_at,assignment_instructions,assignment_due_date,recording_url)
VALUES(1,1,1,'Synthetic week','[{"title":"Synthetic worksheet","url":"https://materials.example.test/worksheet"}]','Synthetic transcript','2026-01-02T00:00:00Z','2026-01-02T00:00:00Z','Synthetic assignment instructions','2026-01-10T00:00:00Z','https://recordings.example.test/fixture');
INSERT INTO public.class_sessions(id,cohort_week_id,title,recording_url,session_date,created_at,status,scheduled_at,visibility_status)
VALUES
 (1,1,'Synthetic class','https://recordings.example.test/fixture','2026-01-05T12:00:00Z','2026-01-04T00:00:00Z','archived','2026-01-05T12:00:00Z','published'),
 (2,1,'Synthetic restricted class','https://recordings.example.test/restricted','2026-01-06T12:00:00Z','2026-01-04T00:00:00Z','archived','2026-01-06T12:00:00Z','locked');
INSERT INTO public.session_attendance(id,session_id,student_id,joined_at)
VALUES(1,1,'10000000-0000-4000-8000-000000000001','2026-01-05T12:00:00Z');
INSERT INTO public.assignments(id,student_id,week_id,github_url,created_at,status,score,comment,submission_file_keys)
VALUES('10000000-0000-4000-8000-000000000002','10000000-0000-4000-8000-000000000001',1,'https://repo.example.test/fixture','2026-01-11 12:00:00','passed',40,'Synthetic submission',ARRAY['legacy/synthetic-assignment.txt','legacy/synthetic-missing.txt']);
INSERT INTO public.threads(id,author_id,title,content,category,created_at,media_urls)
VALUES('10000000-0000-4000-8000-000000000003','10000000-0000-4000-8000-000000000001','Synthetic discussion','Synthetic thread','Learning','2026-01-07T00:00:00Z','["legacy/synthetic-thread.png"]');
INSERT INTO public.replies(id,thread_id,author_id,content,created_at,media_urls)
VALUES('10000000-0000-4000-8000-000000000004','10000000-0000-4000-8000-000000000003','10000000-0000-4000-8000-000000000001','Synthetic reply','2026-01-07T00:01:00Z','["https://discussion.example.test/synthetic.png",null]');
INSERT INTO public.profile(id,bio,avatar_url)
VALUES(1,'Synthetic public profile','https://profile.example.test/synthetic.png');
INSERT INTO public.capstone_projects(student_id,project_title,description,architecture_diagram_url,created_at)
VALUES('10000000-0000-4000-8000-000000000001','Synthetic capstone','Synthetic project','https://capstone.example.test/diagram.png','2026-01-09T00:00:00Z');
INSERT INTO public.student_billing(student_id,total_due,total_paid,billing_status,created_at,updated_at)
VALUES('10000000-0000-4000-8000-000000000001',25000000,25000000,'paid_in_full','2026-01-02T00:00:00Z','2026-01-02T00:00:00Z');
INSERT INTO public.payment_history(id,student_id,amount_paid,gateway,reference_id,created_at)
VALUES(1,'10000000-0000-4000-8000-000000000001',25000000,'paystack','fixture-payment-001','2026-01-02T00:00:00Z');
COMMIT;
