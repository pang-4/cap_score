-- 투표 중복 판단을 표기 차이에 강하게 (2026-11-19). 이미 만들어진 DB에만 적용. 새 DB는 schema.sql에 포함되어 있다.
-- 학번·사번: 서버가 띄어쓰기·하이픈 제거 + 대문자로 맞춰 저장 → 기존 값도 같은 방식으로 맞춤
-- 산업체: 업체명+성명을 띄어쓰기·대소문자 무시하고 비교
BEGIN;
UPDATE votes SET voter_student_no = upper(regexp_replace(voter_student_no, '[[:space:]-]', '', 'g'))
WHERE voter_student_no IS NOT NULL;
DROP INDEX votes_industry_key;
CREATE UNIQUE INDEX votes_industry_key ON votes (lower(replace(voter_org, ' ', '')), lower(replace(voter_name, ' ', ''))) WHERE voter_type = 'industry';
COMMIT;
