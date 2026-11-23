-- 관리자가 팀원 학번을 고칠 수 있게 심사단 FK에 ON UPDATE CASCADE 추가 (2026-11-19).
-- 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
BEGIN;
ALTER TABLE judges DROP CONSTRAINT judges_member_id_team_id_student_no_fkey;
ALTER TABLE judges ADD CONSTRAINT judges_member_id_team_id_student_no_fkey
    FOREIGN KEY (member_id, team_id, student_no) REFERENCES members(id, team_id, student_no) ON DELETE CASCADE ON UPDATE CASCADE;
COMMIT;
