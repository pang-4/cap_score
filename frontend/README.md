# frontend

React + TypeScript (Vite). 휴대폰 화면 기준, 밝은/어두운 모드 자동.

## 개발
```bash
npm install
npm run dev     # http://localhost:5173 — /api 요청은 127.0.0.1:8080 Go 서버로 넘어감
```

## 배포용 빌드
```bash
npm run build   # dist/ 생성 → Go 서버가 같은 주소에서 화면도 함께 내보냄 (FRONTEND_DIR)
```

## 화면
| 주소 | 화면 |
|---|---|
| `/` | 첫 화면: 행사 배경 + 학생 심사단 / 온라인 투표 선택 |
| `/login` | 학생 심사단 로그인: 학부 → 학과 → 팀 선택, 이름·학번 (아래 작은 "관리자 로그인" 링크) |
| `/admin/login` | 관리자 로그인 |
| `/judge` | 평가표: 같은 학부 다른 팀 목록, 팀을 눌러 점수 입력·저장, 최종 제출 |
| `/vote` | 온라인 투표: 소속(학부·교직원·산업체) → 학과 → 학번/사번·이름(산업체는 업체명·성명) → 4개 학부 1·2·3위 |
| `/vote/check` | 내 투표 확인: 소속 → 학번/사번(산업체는 업체명) + 성명 → 투표 완료 여부·시각 |
| `/admin/roster` | 명단·계정: 전체 명단 엑셀 미리보기·승인, 학부별 팀·팀원·심사단, 제출 해제·평가 초기화·심사단 해제 |
| `/admin/operations` | 심사·투표 시작/종료, 팀별 제출 현황, 전체 평가 초기화 |
| `/admin/results` | 심사 결과, 확정/해제, 엑셀·PDF |
| `/admin/voting` | 투표 결과(1·2·3위), 엑셀·PDF |

## 구조
- `src/lib/api.ts` — 서버 호출 (토큰은 localStorage에 저장 → 새로고침해도 로그인 유지, 7시간 뒤 서버에서 만료)
- `src/lib/auth.tsx`, `session.ts` — 로그인 상태, 권한별 화면 보호
- `src/lib/hooks.ts` — 불러오기(`useLoad`)·버튼 동작(`useAction`) 공통
- `src/components/ui.tsx` — 공통 화면 부품 (Page, Button, TextField, Table …)
- `src/pages/` — 화면
