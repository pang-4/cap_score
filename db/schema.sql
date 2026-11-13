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

-- 팀 (분야별 20팀)
CREATE TABLE teams (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    field_id       smallint NOT NULL REFERENCES fields(id),
    name           text NOT NULL,
    project_title  text NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (field_id, name),
    UNIQUE (id, field_id)          -- 투표 선택이 같은 분야 팀인지 FK로 검사하기 위함
);

-- 학생 심사자 (팀당 2명)
CREATE TABLE students (
    id                    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    student_no            text NOT NULL UNIQUE,      -- 학번 = 로그인 아이디
    name                  text NOT NULL,
    team_id               bigint NOT NULL REFERENCES teams(id),
    password_hash         text NOT NULL,             -- 초기값은 '1111'의 해시
    must_change_password  boolean NOT NULL DEFAULT true,
    submitted_at          timestamptz,               -- NULL = 미제출, 값 있음 = 최종 제출
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX students_team_id_idx ON students(team_id);

-- 관리자 (1명, 비밀번호 해시는 서버 첫 실행 시 .env의 ADMIN_PASSWORD로 넣음)
CREATE TABLE admins (
    id             smallint PRIMARY KEY,
    username       text NOT NULL UNIQUE,
    password_hash  text NOT NULL
);

-- 평가 점수 (학생 1명 × 대상 팀 1개 = 1행)
-- 항목은 빈칸(NULL) 허용, 입력된 값만 범위 검사
-- 본인 팀·다른 분야 평가 금지는 백엔드에서 검사
CREATE TABLE evaluations (
    student_id   bigint NOT NULL REFERENCES students(id) ON DELETE CASCADE,
    team_id      bigint NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    creativity   smallint CHECK (creativity  BETWEEN 20 AND 40),
    technical    smallint CHECK (technical   BETWEEN 20 AND 40),
    feasibility  smallint CHECK (feasibility BETWEEN 10 AND 20),
    total        smallint GENERATED ALWAYS AS (creativity + technical + feasibility) STORED,  -- 하나라도 NULL이면 NULL
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (student_id, team_id)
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
    student_id  bigint REFERENCES students(id) ON DELETE CASCADE,
    admin_id    smallint REFERENCES admins(id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL,
    CHECK ((role = 'student' AND student_id IS NOT NULL AND admin_id IS NULL)
        OR (role = 'admin'   AND admin_id   IS NOT NULL AND student_id IS NULL))
);
CREATE INDEX sessions_expires_at_idx ON sessions(expires_at);

-- 일반인 투표 1건 (4개 분야 × 1·2·3위 = 선택 12개)
CREATE TABLE votes (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    voter_token   uuid NOT NULL UNIQUE,      -- 브라우저에 저장하는 투표 기록, 같은 브라우저 재투표 방지
    created_at    timestamptz NOT NULL DEFAULT now()
);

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
    action      text NOT NULL,        -- 예: evaluation.save, student.submit, admin.unsubmit, judging.open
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
