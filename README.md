# 명지전문대학 캡스톤디자인 경진대회 심사·투표 시스템

2026학년도 캡스톤디자인 경진대회(2026. 11. 19.–20.)에서 쓰는 웹 시스템입니다.
학생 심사단이 같은 학부의 다른 팀 작품을 채점하고, 학생·교직원·산업체가 학부별로 마음에 드는 작품 1위 2위 3위에 온라인 투표를 합니다.

## 주요 기능
| 사용자 | 기능 |
|---|---|
| **학생 심사단** | 학부·학과·팀 선택 + 이름·학번으로 로그인 (팀당 먼저 로그인한 2명이 심사단, 한 사람은 학부마다 한 팀, 본인이 속한 팀은 모두 평가 제외) → 같은 학부 다른 팀 점수 입력·저장 → 최종 제출 |
| **온라인 투표** | 학생·교직원·산업체 누구나 → 4개 학부(SMART · AI·SW · HUMAN · ART)마다 1위 2위 3위 선택 → 학번/사번(산업체는 업체명+성명) 1회만 |
| **관리자** | 전체 명단 엑셀 업로드(학부 자동 분리, 미리보기 후 승인) · 심사·투표 시작/종료 · 제출 현황 · 제출 해제/평가 초기화/심사단 해제 · 결과 확정 · 심사·투표 결과 엑셀/PDF |

채점 기준, 순위 계산, 투표 규칙 같은 세부 사항은 [기능명세.md](기능명세.md)를 보세요.

## 화면
| 첫 화면 | 학생 심사단 로그인 |
|---|---|
| ![첫 화면](docs/screenshots/home.webp) | ![학생 심사단 로그인](docs/screenshots/judge-login.webp) |
| **온라인 투표** | **관리자 · 학생 심사 결과** |
| ![온라인 투표](docs/screenshots/vote.webp) | ![관리자 학생 심사 결과](docs/screenshots/admin-results.webp) |
| **관리자 · 온라인 투표 결과** | |
| ![관리자 온라인 투표 결과](docs/screenshots/admin-voting.webp) | |

> 결과 화면의 점수·표는 시험용 데이터입니다.

## 기술 스택
| 영역 | 사용 |
|---|---|
| 화면 | React 19 + TypeScript (Vite), 휴대폰 화면 기준, 밝은/어두운 모드 |
| 서버 | Go (`net/http`, pgx), 화면 파일도 같은 서버에서 제공 |
| DB | PostgreSQL |
| 배포 | 상시 가동 미니 PC + Cloudflare Tunnel (포트 개방 없음, IP 숨김) |

## 폴더 구조
```
backend/    Go API 서버 (실행·테스트·API 목록은 backend/README.md)
frontend/   React 화면 (화면 목록·구조는 frontend/README.md)
db/         schema.sql (테이블 생성), migrations/ (기존 DB 변경분)
```

## 문서
| 파일 | 내용 |
|---|---|
| [기능명세.md](기능명세.md) | 확정된 기능 명세 |
| [보류.md](보류.md) | 보류·결정 대기 항목 |
| [DB설계.md](DB설계.md) | 테이블 설명 |
| [개발원칙.md](개발원칙.md) | 코드 작성 원칙, 시큐어 코딩 규칙 |
| [배포_클라우드플레어.md](배포_클라우드플레어.md) | Cloudflare 터널 배포 방법·기록 |
| [트러블슈팅.md](트러블슈팅.md) | 준비·운영 중 생긴 문제와 해결, 현장 대응표 |

## 로컬 실행
필요한 것: Go, Node.js, PostgreSQL

```bash
# 1) DB 만들기
createdb simsa
psql simsa -f db/schema.sql

# 2) 설정 (.env는 git에 올라가지 않음, 관리자 비밀번호는 여기에만 둠)
cp .env.example .env        # ADMIN_PASSWORD 등 값 채우기

# 3) 화면 빌드
cd frontend && npm install && npm run build && cd ..

# 4) 서버 실행 → http://127.0.0.1:8080
cd backend && go run ./cmd/server
```
명단은 관리자 화면(`/admin/login`)에서 엑셀로 올립니다.

## 테스트
```bash
createdb simsa_test
cd backend && TEST_DATABASE_URL=postgres:///simsa_test go test ./cmd/server -run E2E -v
```
명단 업로드 → 심사단 로그인(동시 로그인 포함) → 심사 → 결과 → 투표 → 확정 → 내려받기까지 한 번에 확인합니다.

## 보안·개인정보
- 관리자 비밀번호, DB 주소 같은 비밀값은 `.env`에만 둡니다 (git 제외).
- 학생 명단 엑셀(`*.xlsx`)과 백업은 저장소에 올리지 않습니다.
- 서버는 `127.0.0.1`에서만 열리고, 외부 접속은 Cloudflare Tunnel로만 받습니다.
- 명단·점수를 바꾸는 작업은 감사 로그를 남기고, 위험한 작업 전에는 DB를 자동으로 백업합니다.
