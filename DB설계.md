# DB 설계 (PostgreSQL 18)

> 기준: [기능명세.md](기능명세.md) v0.3 · 실제 SQL: [db/schema.sql](db/schema.sql)

## 테이블 한눈에 보기

```
fields (분야 4개)
  └─ teams (팀 80개)
       └─ students (심사자 160명) ── sessions (로그인)
            └─ evaluations (학생 × 대상팀 점수, 최대 3,040행)

admins (관리자 1명)        system_state (심사·투표·결과 확정 상태, 1행)
votes (일반인 투표) └─ vote_choices (분야 4 × 1·2·3위 = 12행/투표)
audit_logs (이력)          backups (백업 기록)
```

## 테이블별 설명

### fields — 분야
| 열 | 설명 |
|---|---|
| id, name, sort_order | SMART(1), AI·SW(2), HUMAN(3), ART(4) — 스키마 생성 시 미리 들어감 |

### teams — 팀
| 열 | 설명 |
|---|---|
| field_id | 소속 분야 |
| name | 팀 이름 (같은 분야 안에서 중복 불가) |
| project_title | 작품 이름 |

### students — 학생 심사자
| 열 | 설명 |
|---|---|
| student_no | 학번 = 로그인 아이디 (전체에서 중복 불가) |
| name | 성명 |
| team_id | 소속 팀 → 소속 분야도 여기서 결정 |
| password_hash | 비밀번호 해시 (초기 `1111`) |
| must_change_password | true면 로그인 후 비밀번호 변경 화면으로 보냄. 비밀번호 초기화 시 다시 true |
| submitted_at | 최종 제출 시각. 비어 있으면 미제출. 관리자 제출 해제 = 이 값을 비움 |

### evaluations — 평가 점수
| 열 | 설명 |
|---|---|
| (student_id, team_id) | 기본키 → 학생 1명이 같은 팀에 점수 1건만 (중복 기록 방지) |
| creativity / technical / feasibility | 각각 20~40 / 20~40 / 10~20, **빈칸 허용** |
| total | 세 항목 합. 하나라도 비면 자동으로 빈칸 → **유효 평가 판별에 사용** |

- 저장 = 이 행을 넣거나 덮어씀
- 학생 삭제·교체 시 그 학생의 점수는 함께 삭제 (기능명세 4.1)
- 본인 팀 평가 금지, 같은 분야 여부는 백엔드에서 검사

### admins — 관리자
- `admin` 1명. 서버가 처음 실행될 때 `.env`의 `ADMIN_PASSWORD`를 해시로 바꿔 넣음 (SQL 파일·저장소에 비밀번호를 적지 않기 위해)

### system_state — 운영 상태 (항상 1행)
| 열 | 값 |
|---|---|
| judging_status | `ready`(시작 전) → `open`(심사 중) → `closed`(종료) |
| voting_status | `ready` → `open` → `closed` (심사와 별도) |
| results_finalized | 결과 확정 여부. true면 점수·명단 변경과 초기화를 모두 막음 |

### sessions — 로그인
- 로그인할 때 임의 토큰을 발급하고 DB에는 해시만 저장
- "로그인 유지 없음": 토큰은 브라우저 메모리에만 두어 새로고침·창 닫기 시 사라짐

### votes / vote_choices — 일반인 투표
| 열 | 설명 |
|---|---|
| votes.voter_token | 브라우저에 저장하는 투표 기록값. 같은 값으로는 두 번 투표 불가 |
| vote_choices (field_id, rank, team_id) | 분야별 1·2·3위 선택. 투표 1건 = 12행 |

- 한 분야 안에서 같은 팀 두 번 선택 불가 (DB 제약)
- 다른 분야 팀 선택 불가 (DB 제약)
- 4개 분야 12개를 모두 골랐는지는 백엔드에서 한 트랜잭션으로 검사 후 저장

### audit_logs — 이력
- 누가(`actor_role`, `actor_id`), 언제(`at`), 무엇을(`action`, `detail`)

### backups — 백업 기록
- 이벤트 발생 시 `pg_dump`로 서버 백업 폴더에 파일 저장, 이 표에는 시각·이유·파일 경로 기록

## 결과 계산 (저장하지 않고 조회할 때 계산)

```sql
-- 팀별: 제출한 학생의 유효 평가(total 있음)만
SELECT e.team_id,
       avg(e.total)        AS 평균,
       stddev_pop(e.total) AS 표준편차,
       sum(e.total)        AS 누적총점,
       count(e.total)      AS 평가인원     -- / 38
FROM evaluations e
JOIN students s ON s.id = e.student_id
WHERE s.submitted_at IS NOT NULL
  AND e.total IS NOT NULL
GROUP BY e.team_id;
```
- 순위: 분야별로 평균 → 누적 총점 순 정렬, 둘 다 같으면 공동 순위 (`RANK()`)
- 투표 순위: 분야별로 1위 표 → 2위 표 → 3위 표 수 순, 모두 같으면 공동 순위

## 확인이 필요한 것

1. **표준편차 종류** — 위 예시는 모집단 표준편차(`stddev_pop`, ÷N). 엑셀 `STDEV`(표본, ÷N-1)와 맞추려면 `stddev_samp`
2. **로그인 세션 만료 시간** — 새로고침하면 어차피 로그아웃되지만, 창을 켜 둔 채 방치했을 때 몇 시간 뒤 끊을지 (예: 3시간)
3. **결과 확정 후** 관리자도 명단 수정·평가 초기화를 못 하게 막는 것으로 설계함 (해제하면 다시 가능)
