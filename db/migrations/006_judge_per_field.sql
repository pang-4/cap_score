-- 심사단 중복 제한을 "한 사람 한 팀"에서 "학부(분야)마다 한 팀"으로 바꿈 (2026-11-18).
-- 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
BEGIN;
ALTER TABLE judges ADD COLUMN field_id smallint;
UPDATE judges j SET field_id = t.field_id FROM teams t WHERE t.id = j.team_id;
ALTER TABLE judges ALTER COLUMN field_id SET NOT NULL;
ALTER TABLE judges ADD FOREIGN KEY (team_id, field_id) REFERENCES teams(id, field_id) ON DELETE CASCADE;
ALTER TABLE judges DROP CONSTRAINT judges_student_no_key;
ALTER TABLE judges ADD CONSTRAINT judges_student_no_field_id_key UNIQUE (student_no, field_id);

-- 본인이 속한 팀(여러 팀 소속이면 모두)에 매긴 점수는 지운다
DELETE FROM evaluations e USING judges j, members m
WHERE e.judge_id = j.id AND m.team_id = e.team_id AND m.student_no = j.student_no;
COMMIT;
