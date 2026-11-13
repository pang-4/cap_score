-- 온라인 투표에 교직원 추가 (2026-11-13). 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
BEGIN;
ALTER TABLE votes ADD COLUMN voter_type text NOT NULL DEFAULT 'student' CHECK (voter_type IN ('student', 'staff'));
ALTER TABLE votes ALTER COLUMN voter_field_id DROP NOT NULL;
ALTER TABLE votes ALTER COLUMN department_id DROP NOT NULL;
ALTER TABLE votes ADD CONSTRAINT votes_voter_check
    CHECK ((voter_type = 'student' AND voter_field_id IS NOT NULL AND department_id IS NOT NULL)
        OR (voter_type = 'staff'   AND voter_field_id IS NULL     AND department_id IS NULL));
COMMIT;
