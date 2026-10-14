DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM academy.courses WHERE status = 'published' AND NOT applications_open) THEN
  RAISE EXCEPTION 'Cannot remove course admissions while published courses have registration closed; review rollback explicitly';
 END IF;
END $$;
ALTER TABLE academy.courses DROP CONSTRAINT academy_course_admissions_published;
ALTER TABLE academy.courses DROP COLUMN applications_open;
