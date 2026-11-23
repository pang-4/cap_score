# backend

Go API 서버. DB 스키마는 `../db/schema.sql`, 설정은 `../.env` (`.env.example` 참고).

## 실행
```bash
go run ./cmd/server        # http://127.0.0.1:8080 (로컬에서만 열림)
```

## 통합 테스트
명단 엑셀 → 심사단 로그인(팀당 2명, 동시 로그인 4명 중 2명만 성공, 한 사람은 학부마다 한 팀, 소속 팀 전부 평가 제외, 심사단 해제) → 심사 → 결과 → 투표 → 확정 → 내려받기까지 확인한다.
DB를 비우고 다시 만들기 때문에 이름이 `_test`로 끝나는 DB에서만 돈다.
```bash
createdb simsa_test
TEST_DATABASE_URL=postgres:///simsa_test go test ./cmd/server -run E2E -v
```

## 구조
| 패키지 | 역할 |
|---|---|
| `cmd/server` | 서버 시작, 경로 연결, 통합 테스트 |
| `internal/auth` | 관리자 로그인(비밀번호), 심사단 로그인(팀·이름·학번 + 자리 확보), 세션, 권한 검사 |
| `internal/roster` | 전체 명단 엑셀 미리보기·승인 반영(학부별 자동 분리), 분야별 명단 |
| `internal/judging` | 심사단 점수 저장·제출, 진행 현황, 제출 해제, 심사단 해제, 평가 초기화 |
| `internal/results` | 심사 결과 계산, 엑셀·PDF |
| `internal/voting` | 온라인 투표, 투표 결과, 엑셀·PDF |
| `internal/admin` | 심사·투표 시작/종료, 결과 확정/해제 |
| `internal/ops` | 공통: 트랜잭션 + 감사 로그, 변경 전 백업, 운영 상태 검사 |
| `internal/export` | 공통: 엑셀·PDF 만들기 (수식 인젝션 방지, 한글 폰트) |
| `internal/httpx` | 공통: JSON 입출력, 오류 응답, 보안 헤더 |

## API
| 경로 | 권한 | 설명 |
|---|---|---|
| `GET /api/options` | 누구나 | 학부·학과·팀 목록(팀마다 학과 id, 팀원 정보 없음), 심사·투표 상태 |
| `POST /api/auth/login` | 누구나 | 관리자 로그인 (admin + 비밀번호) |
| `POST /api/auth/judge` | 누구나 | 심사단 로그인 (`teamId`, `studentNo`, `name`) — 팀당 2명, 한 사람은 학부마다 한 팀 |
| `POST /api/auth/logout`, `GET /api/auth/me` | 로그인 | |
| `GET /api/judging` | 심사단 | 내 평가표 (같은 학부에서 본인이 속한 팀을 모두 뺀 팀 + 저장된 점수 + 상태) |
| `PUT /api/judging/evaluations/{teamId}` | 학생 | 점수 저장 (빈칸 허용) |
| `POST /api/judging/submit` | 학생 | 최종 제출 |
| `POST /api/vote` | 누구나 | 투표 (학생·교직원은 학번/사번 1회, 산업체는 업체명+성명 1회) |
| `GET /api/admin/state` | 관리자 | 심사·투표·확정 상태 |
| `POST /api/admin/{judging,voting}/{open,close}` | 관리자 | 시작/종료 |
| `POST /api/admin/results/{finalize,unfinalize}` | 관리자 | 결과 확정/해제 |
| `GET /api/admin/fields` | 관리자 | 학부별 팀·팀원·심사단 수 |
| `GET /api/admin/fields/{fieldId}/roster` | 관리자 | 학부 명단 (팀순서, 팀원, 심사단 자리·제출) |
| `PATCH /api/admin/members/{id}` | 관리자 | 팀원 학번·이름 수정 (`studentNo`, `name`) |
| `POST /api/admin/teams/{teamId}/members` | 관리자 | 팀원 추가 (`studentNo`, `name`) |
| `DELETE /api/admin/members/{id}` | 관리자 | 팀원 삭제 (심사단이면 자리·점수도 삭제, 자동 백업) |
| `GET /api/admin/roster/template.xlsx` | 관리자 | 엑셀 양식 |
| `POST /api/admin/roster/{preview,apply}` | 관리자 | 전체 명단 미리보기 / 승인 반영 (`file`, `token`) |
| `POST /api/admin/judges/{id}/{unsubmit,release}` | 관리자 | 제출 해제 / 심사단 해제(자리·점수 삭제) |
| `GET /api/admin/judging/progress` | 관리자 | 팀별 심사단 로그인·제출 인원 |
| `POST /api/admin/judging/reset` | 관리자 | 평가 초기화 (`judgeId` 없으면 전체) |
| `GET /api/admin/results` | 관리자 | 심사 결과 |
| `GET /api/admin/voting/results` | 관리자 | 투표 결과 |
| `POST /api/vote/check` | 누구나 | 내 투표 확인 (`voterType`, `studentNo` 또는 `organization`, `name`) |
| `GET /api/admin/voting/voters?q=` | 관리자 | 투표자 찾기 (학번·이름·업체명 일부, 최대 30명) |
| `GET /api/admin/results/export/{xlsx,pdf}` | 관리자 | 심사 결과 내려받기 |
| `GET /api/admin/results/judges/{xlsx,pdf}` | 관리자 | 심사단 명단 (최종 제출한 심사단: 학번·이름·소속·학과·팀·제출 시각) |
| `GET /api/admin/voting/export/{xlsx,pdf}?part=results&part=voters&field=1` | 관리자 | 투표 내려받기 (`part`로 내용, `field`로 학부 선택) |
