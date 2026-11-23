# DB 설계 (PostgreSQL 18)

> 기준: [기능명세.md](기능명세.md) v0.3 · 실제 SQL: [db/schema.sql](db/schema.sql)

## 테이블 한눈에 보기

```
fields (학부 4개) ─ departments (학과)
  └─ teams (팀, 엑셀 팀순서)
       └─ members (팀원 명단 — 한 학번이 여러 팀에 있을 수 있음)
            └─ judges (심사단: 로그인한 팀원, 팀당 1·2번 자리) ── sessions (로그인)
                 └─ evaluations (심사단 × 대상팀 점수)

admins (관리자 1명)        system_state (심사·투표·결과 확정 상태, 1행)
votes (온라인 투표, 학번 1개당 1건) └─ vote_choices (학부 4 × 1·2·3위 = 12행/투표)
audit_logs (이력)          backups (백업 기록)
```

## 테이블별 설명

### fields — 학부
| 열 | 설명 |
|---|---|
| id, name, sort_order | SMART(1), AI·SW(2), HUMAN(3), ART(4) — 스키마 생성 시 미리 들어감 (엑셀의 `AI.SW`도 AI·SW로 인식) |

### teams — 팀
| 열 | 설명 |
|---|---|
| field_id | 소속 학부 |
| department_id | 학과 (엑셀 학과 열 → departments, 같은 학부의 학과만 FK로 허용). 학과 저장 전에 올린 명단은 비어 있음 |
| name | 팀명 (같은 학부 안에서 중복 불가) |
| sort_order | 엑셀의 팀순서 (화면·결과 모두 이 순서) |

### members — 팀원 명단
| 열 | 설명 |
|---|---|
| team_id, student_no, name | 엑셀 한 줄 = 한 행. 같은 팀 안에서만 학번 중복 불가 (여러 팀 소속 가능) |

### judges — 심사단 (로그인하는 순간 생성)
| 열 | 설명 |
|---|---|
| member_id, team_id, student_no | 어느 팀의 어느 팀원인지 (명단에 실제로 있는 팀원만 가능 — FK) |
| slot | 1 또는 2. **UNIQUE (team_id, slot)** → 동시에 로그인해도 팀당 최대 2명 |
| field_id | 팀의 학부. FK (team_id, field_id) → teams로 팀과 일치 보장 |
| (student_no, field_id) | **UNIQUE** → 한 사람은 학부마다 한 팀에서만 심사단 (다른 학부 팀은 따로 가능) |
| submitted_at | 최종 제출 시각. 관리자 제출 해제 = 이 값을 비움 |

- 로그인: 팀 행을 잠그고 빈 자리(1 → 2)에 넣음. 자리가 없으면 "이미 2명의 심사단이 심사를 하는 중입니다."
- 심사단 해제: 행 삭제 → 점수·로그인 세션도 함께 삭제 (CASCADE)
- 명단 재업로드로 심사단인 팀원이 빠지면 심사단·점수도 함께 삭제 (미리보기에 표시)

### evaluations — 평가 점수
| 열 | 설명 |
|---|---|
| (judge_id, team_id) | 기본키 → 심사단 1명이 같은 팀에 점수 1건만 |
| creativity / technical / feasibility | 각각 20~40 / 20~40 / 10~20, **빈칸 허용** |
| total | 세 항목 합. 하나라도 비면 자동으로 빈칸 → **유효 평가 판별에 사용** |

### admins — 관리자
- `admin` 1명. 서버가 처음 실행될 때 `.env`의 `ADMIN_PASSWORD`를 해시로 바꿔 넣음 (SQL 파일·저장소에 비밀번호를 적지 않기 위해)

### system_state — 운영 상태 (항상 1행)
| 열 | 값 |
|---|---|
| judging_status | `ready`(시작 전) → `open`(심사 중) → `closed`(종료) |
| voting_status | `ready` → `open` → `closed` (심사와 별도) |
| results_finalized | 결과 확정 여부. true면 점수 변경·평가 초기화·명단 수정을 모두 막음 |

### sessions — 로그인
- 관리자(admin_id) 또는 심사단(judge_id) 중 하나. 임의 토큰을 발급하고 DB에는 해시만 저장
- "로그인 유지 없음": 토큰은 브라우저 메모리에만 두어 새로고침·창 닫기 시 사라짐
- 만료: 로그인 후 7시간 (`expires_at = created_at + 7시간`)

### departments — 학과
| 열 | 설명 |
|---|---|
| field_id | 소속 학부 (학부 = 심사 분야) |
| name, sort_order | 학과 이름, 리스트 표시 순서 |

### votes / vote_choices — 온라인 투표
| 열 | 설명 |
|---|---|
| votes.voter_type | `student`(학생) / `staff`(교직원) / `industry`(산업체). 교직원·산업체는 학부·학과 없음 (CHECK 제약). voter_org = 산업체 업체명 / 교직원 부서 (학생은 비움) |
| votes.voter_student_no | 학번·사번 (산업체는 없음). **같은 번호는 한 번만** (부분 UNIQUE 인덱스). 서버가 띄어쓰기·하이픈 제거, 대문자, 전각→반각으로 맞춰 저장 |
| votes.voter_org | 업체명 (산업체), 부서 (교직원). 산업체는 **업체명+성명 한 번만** (띄어쓰기·대소문자 무시 UNIQUE 인덱스) |
| votes.voter_name | 투표자 이름 |
| votes.voter_field_id, department_id | 고른 학부·학과 (고른 학부에 속한 학과만 가능) |
| vote_choices (field_id, rank, team_id) | 학부별 1·2·3위 작품. 투표 1건 = 12행 |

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
       sum(e.total)        AS 누적총점,
       count(e.total)      AS 평가인원     -- / 같은 학부 다른 팀의 심사단 자리 수
FROM evaluations e
JOIN judges j ON j.id = e.judge_id
WHERE j.submitted_at IS NOT NULL
  AND e.total IS NOT NULL
GROUP BY e.team_id;
```
- 순위: 분야별로 평균 → 누적 총점 순 정렬, 둘 다 같으면 공동 순위 (`RANK()`)
- 투표 순위: 분야별로 점수(1위 표 ×3 + 2위 표 ×2 + 3위 표 ×1) 높은 순, 같으면 공동 순위 (2026-11-20 변경, 저장 구조는 그대로)

## 결정 사항

- 표준편차는 계산·표시하지 않음
- 로그인 세션은 7시간 후 만료
- 결과 확정 중에는 점수 변경·평가 초기화·명단 수정 금지 (해제하면 다시 가능)
