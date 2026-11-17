-- 학과 이름을 명단 엑셀 표기로 맞춤 (2026-11-17). 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
-- id는 그대로라 팀·투표에 연결된 학과는 바뀌지 않고 이름만 바뀐다.
BEGIN;
UPDATE departments SET name = '부동산경영학과'   WHERE field_id = 3 AND name = '부동산경영과';
UPDATE departments SET name = '사회복지학과'     WHERE field_id = 3 AND name = '사회복지과';
UPDATE departments SET name = '패션리빙디자인과' WHERE field_id = 4 AND name = '패션·리빙디자인과';
UPDATE departments SET name = '사회체육학과'     WHERE field_id = 4 AND name = '사회체육과';
COMMIT;
