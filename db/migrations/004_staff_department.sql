-- 교직원 투표에 부서 추가 (2026-11-16). 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
-- 교직원 부서는 산업체 업체명과 같은 voter_org 열에 저장한다. 이전에 부서 없이 들어온 교직원 표는 '미입력'으로 채운다.
BEGIN;
ALTER TABLE votes DROP CONSTRAINT votes_voter_check;
UPDATE votes SET voter_org = '미입력' WHERE voter_type = 'staff' AND voter_org IS NULL;
ALTER TABLE votes ADD CONSTRAINT votes_voter_check CHECK (
    (voter_type = 'student'  AND voter_student_no IS NOT NULL AND voter_org IS NULL     AND voter_field_id IS NOT NULL AND department_id IS NOT NULL)
 OR (voter_type = 'staff'    AND voter_student_no IS NOT NULL AND voter_org IS NOT NULL AND voter_field_id IS NULL     AND department_id IS NULL)
 OR (voter_type = 'industry' AND voter_student_no IS NULL     AND voter_org IS NOT NULL AND voter_field_id IS NULL     AND department_id IS NULL));
COMMIT;
