-- 팀에 학과 추가 (2026-11-16). 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
-- 명단 엑셀의 학과 열을 저장해 심사단 로그인에서 학부 → 학과 → 팀 순으로 고른다.
-- 기존 팀은 비어 있으므로 명단 엑셀을 다시 올려야 채워진다.
BEGIN;
ALTER TABLE teams ADD COLUMN department_id bigint;
ALTER TABLE teams ADD FOREIGN KEY (department_id, field_id) REFERENCES departments(id, field_id);
COMMIT;
