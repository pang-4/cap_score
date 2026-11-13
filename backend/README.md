# backend

Go API 서버. DB 스키마는 `../db/schema.sql`, 설정은 `../.env` (`.env.example` 참고).

## 실행
```bash
go run ./cmd/server        # http://127.0.0.1:8080 (로컬에서만 열림)
```

## 통합 테스트
실제 규모(4개 분야 × 20팀 × 2명)로 명단 등록 → 심사 → 결과 → 투표 → 확정 → 내려받기까지 확인한다.
DB를 비우고 다시 만들기 때문에 이름이 `_test`로 끝나는 DB에서만 돈다.
```bash
createdb simsa_test
TEST_DATABASE_URL=postgres:///simsa_test go test ./cmd/server -run E2E -v
```

## 구조
| 패키지 | 역할 |
|---|---|
| `cmd/server` | 서버 시작, 경로 연결, 통합 테스트 |
| `internal/auth` | 로그인·로그아웃·비밀번호 변경, 세션, 권한 검사 |
| `internal/roster` | 명단 엑셀 양식·미리보기·승인 반영, 학생 수정, 비밀번호 초기화 |
| `internal/judging` | 학생 점수 저장·제출, 진행 현황, 제출 해제, 평가 초기화 |
| `internal/results` | 심사 결과 계산, 엑셀·PDF |
| `internal/voting` | 온라인 투표, 투표 결과, 엑셀·PDF |
| `internal/admin` | 심사·투표 시작/종료, 결과 확정/해제 |
| `internal/ops` | 공통: 트랜잭션 + 감사 로그, 변경 전 백업, 운영 상태 검사 |
| `internal/export` | 공통: 엑셀·PDF 만들기 (수식 인젝션 방지, 한글 폰트) |
| `internal/httpx` | 공통: JSON 입출력, 오류 응답, 보안 헤더 |

## API
| 경로 | 권한 | 설명 |
|---|---|---|
| `POST /api/auth/login` | 누구나 | 학번 또는 admin 로그인 |
| `POST /api/auth/logout`, `GET /api/auth/me` | 로그인 | |
| `POST /api/auth/password` | 학생 | 비밀번호 변경 (1111 금지, 확인값 일치) |
| `GET /api/judging` | 학생 | 내 평가표 (19팀 + 저장된 점수 + 상태) |
| `PUT /api/judging/evaluations/{teamId}` | 학생 | 점수 저장 (빈칸 허용) |
| `POST /api/judging/submit` | 학생 | 최종 제출 |
| `GET /api/vote/options` | 누구나 | 학부·학과·작품 목록, 투표 상태 |
| `POST /api/vote` | 누구나 | 투표 (학번 1회) |
| `GET /api/admin/state` | 관리자 | 심사·투표·확정 상태 |
| `POST /api/admin/{judging,voting}/{open,close}` | 관리자 | 시작/종료 |
| `POST /api/admin/results/{finalize,unfinalize}` | 관리자 | 결과 확정/해제 |
| `GET /api/admin/fields` | 관리자 | 분야별 팀·학생 수 |
| `GET /api/admin/fields/{fieldId}/roster` | 관리자 | 분야 명단 |
| `GET /api/admin/roster/template.xlsx` | 관리자 | 엑셀 양식 |
| `POST /api/admin/fields/{fieldId}/roster/{preview,apply}` | 관리자 | 엑셀 미리보기 / 승인 반영 (`file`, `token`) |
| `PATCH /api/admin/students/{id}` | 관리자 | 학생 수정 (학번 변경 = 교체) |
| `POST /api/admin/students/{id}/{reset-password,unsubmit}` | 관리자 | 비밀번호 초기화 / 제출 해제 |
| `GET /api/admin/judging/progress` | 관리자 | 팀별 제출 인원 |
| `POST /api/admin/judging/reset` | 관리자 | 평가 초기화 (`studentId` 없으면 전체) |
| `GET /api/admin/results` | 관리자 | 심사 결과 |
| `GET /api/admin/voting/results` | 관리자 | 투표 결과 |
| `GET /api/admin/{results,voting}/export/{xlsx,pdf}` | 관리자 | 내려받기 |
