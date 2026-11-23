-- 학생 심사 시스템 DB 스키마 (PostgreSQL 18)
-- 설계 설명: ../DB설계.md

BEGIN;

-- 분야 (4개 고정, 미리 등록)
CREATE TABLE fields (
    id          smallint PRIMARY KEY,
    name        text NOT NULL UNIQUE,
    sort_order  smallint NOT NULL UNIQUE
);

INSERT INTO fields (id, name, sort_order) VALUES
    (1, 'SMART', 1),
    (2, 'AI·SW', 2),
    (3, 'HUMAN', 3),
    (4, 'ART',   4);

-- 팀 (명단 엑셀의 팀순서대로)
CREATE TABLE teams (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    field_id    smallint NOT NULL REFERENCES fields(id),
    department_id bigint,         -- 학과 (명단 엑셀의 학과 열, 같은 학부의 학과만 — 아래 departments 뒤에서 FK 추가)
    name        text NOT NULL,
    sort_order  integer NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (field_id, name),
    UNIQUE (id, field_id)          -- 투표 선택이 같은 분야 팀인지 FK로 검사하기 위함
);

-- 팀원 명단. 한 사람(학번)이 여러 팀에 있을 수 있다.
CREATE TABLE members (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    team_id     bigint NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    student_no  text NOT NULL,
    name        text NOT NULL,
    UNIQUE (team_id, student_no),
    UNIQUE (id, team_id, student_no)   -- 심사단이 실제 팀원인지 FK로 검사하기 위함
);
CREATE INDEX members_student_no_idx ON members(student_no);

-- 심사단: 팀원이 로그인하는 순간 그 팀의 1번 또는 2번 자리를 차지한다.
--   UNIQUE (team_id, slot)          → 동시에 로그인해도 팀당 최대 2명
--   UNIQUE (student_no, field_id)   → 한 사람은 학부(분야)마다 한 팀에서만 심사단 (다른 학부 팀이면 따로 가능)
CREATE TABLE judges (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    member_id     bigint NOT NULL UNIQUE,
    team_id       bigint NOT NULL,
    field_id      smallint NOT NULL,     -- 팀의 학부 (FK로 팀과 일치 보장)
    student_no    text NOT NULL,
    slot          smallint NOT NULL CHECK (slot IN (1, 2)),
    claimed_at    timestamptz NOT NULL DEFAULT now(),
    submitted_at  timestamptz,           -- NULL = 미제출, 값 있음 = 최종 제출
    UNIQUE (team_id, slot),
    UNIQUE (student_no, field_id),
    FOREIGN KEY (member_id, team_id, student_no) REFERENCES members(id, team_id, student_no) ON DELETE CASCADE ON UPDATE CASCADE,  -- 관리자가 학번을 고치면 심사단 학번도 따라감
    FOREIGN KEY (team_id, field_id) REFERENCES teams(id, field_id) ON DELETE CASCADE
);

-- 관리자 (1명, 비밀번호 해시는 서버 첫 실행 시 .env의 ADMIN_PASSWORD로 넣음)
CREATE TABLE admins (
    id             smallint PRIMARY KEY,
    username       text NOT NULL UNIQUE,
    password_hash  text NOT NULL
);

-- 평가 점수 (심사단 1명 × 대상 팀 1개 = 1행)
-- 항목은 빈칸(NULL) 허용, 입력된 값만 범위 검사
-- 본인이 속한 팀(여러 팀이면 모두)·다른 분야 평가 금지는 백엔드에서 검사
CREATE TABLE evaluations (
    judge_id     bigint NOT NULL REFERENCES judges(id) ON DELETE CASCADE,
    team_id      bigint NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    creativity   smallint CHECK (creativity  BETWEEN 20 AND 40),
    technical    smallint CHECK (technical   BETWEEN 20 AND 40),
    feasibility  smallint CHECK (feasibility BETWEEN 10 AND 20),
    total        smallint GENERATED ALWAYS AS (creativity + technical + feasibility) STORED,  -- 하나라도 NULL이면 NULL
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (judge_id, team_id)
);
CREATE INDEX evaluations_team_id_idx ON evaluations(team_id);

-- 운영 상태 (1행만 존재)
CREATE TABLE system_state (
    id                  boolean PRIMARY KEY DEFAULT true CHECK (id),
    judging_status      text NOT NULL DEFAULT 'ready'  CHECK (judging_status IN ('ready', 'open', 'closed')),
    judging_opened_at   timestamptz,
    judging_closed_at   timestamptz,
    voting_status       text NOT NULL DEFAULT 'ready'  CHECK (voting_status IN ('ready', 'open', 'closed')),
    voting_opened_at    timestamptz,
    voting_closed_at    timestamptz,
    results_finalized   boolean NOT NULL DEFAULT false,
    results_finalized_at timestamptz
);
INSERT INTO system_state DEFAULT VALUES;

-- 로그인 세션 (토큰 해시만 저장)
CREATE TABLE sessions (
    token_hash  bytea PRIMARY KEY,
    role        text NOT NULL CHECK (role IN ('admin', 'student')),
    judge_id    bigint REFERENCES judges(id) ON DELETE CASCADE,   -- 심사단 해제 시 로그인도 끊김
    admin_id    smallint REFERENCES admins(id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    CHECK ((role = 'student' AND judge_id IS NOT NULL AND admin_id IS NULL)
        OR (role = 'admin'   AND admin_id IS NOT NULL AND judge_id IS NULL))
);
CREATE INDEX sessions_expires_at_idx ON sessions(expires_at);

-- 학과 (학부 = 분야, 온라인 투표자가 소속 선택에 사용)
CREATE TABLE departments (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    field_id    smallint NOT NULL REFERENCES fields(id),
    name        text NOT NULL,
    sort_order  smallint NOT NULL DEFAULT 0,
    UNIQUE (field_id, name),
    UNIQUE (id, field_id)
);
ALTER TABLE teams ADD FOREIGN KEY (department_id, field_id) REFERENCES departments(id, field_id);

INSERT INTO departments (field_id, name, sort_order) VALUES
    (1, '기계공학과',           1),
    (1, '산업경영공학과',       2),
    (1, '전기공학과',           3),
    (1, '토목공학과',           4),
    (1, '지적공간정보학과',     5),
    (1, '드론정보공학과',       6),
    (1, '산학AI융합지원센터',   7),
    (2, 'AI게임소프트웨어학과', 1),
    (2, '컴퓨터공학과',         2),
    (2, '컴퓨터보안공학과',     3),
    (2, '전자공학과',           4),
    (2, '정보통신공학과',       5),
    (2, 'AI 빅데이터학과(조기취업계약학과)', 6),
    (2, 'AI 융합서비스학과(조기취업계약학과)', 7),
    (3, '경영학과', 1),
    (3, '세무회계과', 2),
    (3, '부동산경영학과', 3),
    (3, '사회복지학과', 4),
    (3, '공공행정서비스과', 5),
    (3, '항공서비스과', 6),
    (3, '중국어비즈니스과', 7),
    (3, '일본어과', 8),
    (3, '문예창작과', 9),
    (3, '유아교육학과', 10),
    (3, '청소년교육상담과', 11),
    (4, '산업디자인학과', 1),
    (4, '패션리빙디자인과', 2),
    (4, '커뮤니케이션디자인과', 3),
    (4, 'AI미디어디자인학과', 4),
    (4, '사회체육학과', 5),
    (4, '뷰티매니지먼트과 방송스타일디렉터전공', 6),
    (4, '보건의료정보과', 7),
    (4, '실용음악과', 8),
    (4, '연극영상학과', 9);

-- 온라인 투표 1건 (4개 학부 × 1·2·3위 = 선택 12개). 학생·교직원·산업체
CREATE TABLE votes (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    voter_type        text NOT NULL DEFAULT 'student' CHECK (voter_type IN ('student', 'staff', 'industry')),  -- 학생 / 교직원 / 산업체
    voter_student_no  text CHECK (btrim(voter_student_no) <> ''),  -- 학번·사번 (산업체는 없음)
    voter_org         text CHECK (btrim(voter_org) <> ''),         -- 산업체는 업체명, 교직원은 부서
    voter_name        text NOT NULL CHECK (btrim(voter_name) <> ''),
    voter_field_id    smallint,
    department_id     bigint,
    created_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (department_id, voter_field_id) REFERENCES departments(id, field_id),  -- 고른 학부의 학과만
    -- 학생: 학번·학부·학과 / 교직원: 사번만 / 산업체: 업체명만 (학부·학과 없음)
    CONSTRAINT votes_voter_check CHECK (
        (voter_type = 'student'  AND voter_student_no IS NOT NULL AND voter_org IS NULL     AND voter_field_id IS NOT NULL AND department_id IS NOT NULL)
     OR (voter_type = 'staff'    AND voter_student_no IS NOT NULL AND voter_org IS NOT NULL AND voter_field_id IS NULL     AND department_id IS NULL)
     OR (voter_type = 'industry' AND voter_student_no IS NULL     AND voter_org IS NOT NULL AND voter_field_id IS NULL     AND department_id IS NULL))
);
CREATE UNIQUE INDEX votes_voter_student_no_key ON votes (voter_student_no) WHERE voter_student_no IS NOT NULL;  -- 학번·사번 1개당 1회
-- 업체명+성명 1회 (띄어쓰기·대소문자만 다른 것도 같은 사람으로 봄). 학번·사번은 서버가 한 표기로 맞춰 저장한다.
CREATE UNIQUE INDEX votes_industry_key ON votes (lower(replace(voter_org, ' ', '')), lower(replace(voter_name, ' ', ''))) WHERE voter_type = 'industry';

CREATE TABLE vote_choices (
    vote_id   bigint   NOT NULL REFERENCES votes(id) ON DELETE CASCADE,
    field_id  smallint NOT NULL REFERENCES fields(id),
    rank      smallint NOT NULL CHECK (rank BETWEEN 1 AND 3),
    team_id   bigint   NOT NULL,
    PRIMARY KEY (vote_id, field_id, rank),
    UNIQUE (vote_id, field_id, team_id),                              -- 한 분야 안에서 같은 팀 중복 선택 금지
    FOREIGN KEY (team_id, field_id) REFERENCES teams(id, field_id) ON DELETE CASCADE  -- 해당 분야 팀만 선택 가능
);
CREATE INDEX vote_choices_team_id_idx ON vote_choices(team_id);

-- 감사 로그
CREATE TABLE audit_logs (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at          timestamptz NOT NULL DEFAULT now(),
    actor_role  text NOT NULL CHECK (actor_role IN ('admin', 'student', 'public', 'system')),
    actor_id    text,                 -- 학번 또는 admin
    action      text NOT NULL,        -- 예: judge.login, evaluation.save, judging.submit, judge.release, judging.open
    detail      jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_logs_at_idx ON audit_logs(at);

-- 백업 기록 (실제 백업 파일은 서버의 백업 폴더에 pg_dump로 저장)
CREATE TABLE backups (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at         timestamptz NOT NULL DEFAULT now(),
    reason     text NOT NULL,         -- 예: judging.open, evaluations.reset_all
    file_path  text NOT NULL
);

COMMIT;
