-- 온라인 투표에 산업체 추가 (2026-11-14). 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
-- 산업체는 학번 대신 업체명, 중복 투표는 업체명+성명으로 막는다 (같은 업체의 다른 사람은 투표 가능).
BEGIN;
ALTER TABLE votes DROP CONSTRAINT votes_voter_check;
ALTER TABLE votes DROP CONSTRAINT votes_voter_type_check;
ALTER TABLE votes ADD CONSTRAINT votes_voter_type_check CHECK (voter_type IN ('student', 'staff', 'industry'));
ALTER TABLE votes ALTER COLUMN voter_student_no DROP NOT NULL;
ALTER TABLE votes ADD COLUMN voter_org text CHECK (btrim(voter_org) <> '');
ALTER TABLE votes DROP CONSTRAINT votes_voter_student_no_key;
CREATE UNIQUE INDEX votes_voter_student_no_key ON votes (voter_student_no) WHERE voter_student_no IS NOT NULL;
CREATE UNIQUE INDEX votes_industry_key ON votes (voter_org, voter_name) WHERE voter_type = 'industry';
ALTER TABLE votes ADD CONSTRAINT votes_voter_check CHECK (
    (voter_type = 'student'  AND voter_student_no IS NOT NULL AND voter_org IS NULL     AND voter_field_id IS NOT NULL AND department_id IS NOT NULL)
 OR (voter_type = 'staff'    AND voter_student_no IS NOT NULL AND voter_org IS NULL     AND voter_field_id IS NULL     AND department_id IS NULL)
 OR (voter_type = 'industry' AND voter_student_no IS NULL     AND voter_org IS NOT NULL AND voter_field_id IS NULL     AND department_id IS NULL));
COMMIT;
