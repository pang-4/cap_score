package main

// 통합 테스트: 명단 엑셀 → 심사단 로그인(팀당 2명·한 사람 한 팀·동시 로그인) → 심사 → 결과 → 온라인 투표 → 확정까지 확인한다.
// 실행: createdb simsa_test && TEST_DATABASE_URL=postgres:///simsa_test go test ./cmd/server -run E2E -v
// DB를 비우고 다시 만들기 때문에 이름이 _test로 끝나는 DB에서만 돈다.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuri/excelize/v2"

	"simsa/internal/config"
	"simsa/internal/limit"
)

const (
	testAdminPassword = "test-admin-pw"
	teamsPerField     = 5
	multiNo           = "MULTI01" // 세 팀(AI·SW 1·2팀, HUMAN 2팀)에 이름이 있는 사람
)

// 시험은 한 IP에서 빠르게 많이 요청하므로 IP별 한도를 사실상 끈다 (한도 자체는 internal/limit에서 시험).
var noLimit = limit.Rule{PerSec: 1e6, Burst: 1e6}

var fieldNames = []string{"SMART", "AI.SW", "HUMAN", "ART"} // 엑셀 표기 그대로 (AI.SW = AI·SW)

// 학부별 시험 학과: 엑셀 표기 → DB 학과 이름. 띄어쓰기·가운뎃점·"학과/과" 차이를 맞추는지 확인한다.
var fieldDepts = [][2]string{
	{"기계공학과", "기계공학과"},
	{"컴퓨터 공학과", "컴퓨터공학과"},
	{"사회복지과", "사회복지학과"},
	{"패션·리빙디자인과", "패션리빙디자인과"},
}

func TestE2E(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL이 없어 건너뜀")
	}
	ctx := context.Background()
	db, err := openDB(ctx, url)
	must(t, err)
	defer db.Close()
	resetDatabase(t, ctx, db)

	cfg := config.Config{DatabaseURL: url, AdminPassword: testAdminPassword, BackupDir: t.TempDir()}
	handler, err := newHandler(ctx, db, cfg, noLimit, noLimit)
	must(t, err)
	srv := httptest.NewServer(handler)
	defer srv.Close()

	admin := &client{t: t, base: srv.URL}
	admin.expect(200, "POST", "/api/auth/login", map[string]string{"username": "admin", "password": testAdminPassword}, &admin.session)

	t.Log("명단: 잘못된 파일은 문제 목록 → 정상 파일 미리보기 → 틀린 토큰 거부 → 승인")
	var bad preview
	admin.upload(200, "/api/admin/roster/preview", rosterFile(t, func(r [][]any) [][]any {
		return append(r, []any{"SMART", "", "팀02", "", "새사람", "X1", 9})
	}), "", &bad)
	if len(bad.Problems) == 0 || bad.Token != "" {
		t.Fatalf("팀순서가 다른 줄을 통과시킴: %+v", bad.Problems)
	}
	var badDept preview
	admin.upload(200, "/api/admin/roster/preview", rosterFile(t, func(r [][]any) [][]any {
		r[0][1] = "없는학과"
		return r
	}), "", &badDept)
	if len(badDept.Problems) != 1 || !strings.Contains(badDept.Problems[0], "없는 학과") || badDept.Token != "" {
		t.Fatalf("없는 학과를 통과시킴: %+v", badDept.Problems)
	}
	var pv preview
	file := rosterFile(t, nil)
	admin.upload(200, "/api/admin/roster/preview", file, "", &pv)
	if len(pv.Problems) > 0 || pv.Token == "" || len(pv.Diff.Teams) != 4*teamsPerField || len(pv.Warnings) != 2 {
		t.Fatalf("미리보기 이상: problems=%v warnings=%v teams=%d", pv.Problems, pv.Warnings, len(pv.Diff.Teams))
	}
	admin.upload(409, "/api/admin/roster/apply", file, "wrong-token", nil)
	admin.upload(200, "/api/admin/roster/apply", file, pv.Token, nil)

	var opts options
	(&client{t: t, base: srv.URL}).expect(200, "GET", "/api/options", nil, &opts)
	team := func(field, n int) int64 { return opts.Fields[field-1].Teams[n-1].ID }
	if opts.Fields[1].Name != "AI·SW" || len(opts.Fields[0].Teams) != teamsPerField || opts.Fields[0].Teams[0].Name != "팀01" {
		t.Fatalf("공개 목록 이상: %+v", opts.Fields[:2])
	}
	for i, f := range opts.Fields { // 모든 팀이 엑셀 표기와 다른 DB 학과 이름에 연결됨
		var want int64
		for _, d := range f.Departments {
			if d.Name == fieldDepts[i][1] {
				want = d.ID
			}
		}
		for _, tm := range f.Teams {
			if want == 0 || tm.DepartmentID == nil || *tm.DepartmentID != want {
				t.Fatalf("%s %s 팀 학과 연결 이상: %v (기대 %s)", f.Name, tm.Name, tm.DepartmentID, fieldDepts[i][1])
			}
		}
	}

	t.Log("심사단 로그인: 명단에 없음 → 거부, 팀당 2명까지, 같은 팀 다시 로그인 가능")
	judge(t, srv.URL, team(1, 1), studentNo(1, 1, 1), "다른이름", 401)
	j11 := judge(t, srv.URL, team(1, 1), studentNo(1, 1, 1), memberName(1, 1, 1), 200)
	j12 := judge(t, srv.URL, team(1, 1), studentNo(1, 1, 2), memberName(1, 1, 2), 200)
	third := judge(t, srv.URL, team(1, 1), studentNo(1, 1, 3), memberName(1, 1, 3), 409)
	if !strings.Contains(third.lastError, "이미 2명의 심사단") {
		t.Fatalf("3번째 로그인 문구: %s", third.lastError)
	}
	judge(t, srv.URL, team(1, 1), studentNo(1, 1, 1), " "+memberName(1, 1, 1)+"(Hong) ", 200) // 띄어쓰기·괄호 표기 무시

	t.Log("새로고침 로그인 유지: 저장된 토큰으로 내 정보 조회, 로그아웃하면 그 토큰은 무효")
	var me struct{ Role, Name, Team string }
	j11.expect(200, "GET", "/api/auth/me", nil, &me)
	if me.Role != "student" || me.Team != "팀01" || me.Name != memberName(1, 1, 1) {
		t.Fatalf("내 정보: %+v", me)
	}
	again := judge(t, srv.URL, team(1, 1), studentNo(1, 1, 1), memberName(1, 1, 1), 200)
	again.expect(204, "POST", "/api/auth/logout", nil, nil)
	again.expect(401, "GET", "/api/auth/me", nil, nil)
	j11.expect(200, "GET", "/api/auth/me", nil, nil) // 다른 기기의 로그인은 그대로

	t.Log("동시 로그인: 같은 팀 4명이 한꺼번에 눌러도 2명만 성공")
	var wg sync.WaitGroup
	attempts := make([]*client, 4)
	for m := 1; m <= 4; m++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			attempts[m-1] = judgeTry(srv.URL, team(1, 2), studentNo(1, 2, m), memberName(1, 2, m))
		}()
	}
	wg.Wait()
	var team2 []*client
	for _, c := range attempts {
		c.t = t
		switch {
		case c.status == 200:
			team2 = append(team2, c)
		case c.status != 409 || !strings.Contains(c.lastError, "이미 2명의 심사단"):
			t.Fatalf("동시 로그인 응답 이상: %d %s", c.status, c.lastError)
		}
	}
	if len(team2) != 2 {
		t.Fatalf("동시 로그인 성공 인원 %d명 (2명이어야 함)", len(team2))
	}

	t.Log("학부마다 한 팀: AI·SW 1팀 심사단이면 AI·SW 2팀은 거부, 다른 학부(HUMAN 2팀)는 가능")
	multi := judge(t, srv.URL, team(2, 1), multiNo, "겸직자", 200)
	other := judge(t, srv.URL, team(2, 2), multiNo, "겸직자", 409)
	if !strings.Contains(other.lastError, "같은 학부의 다른 팀") {
		t.Fatalf("같은 학부 다른 팀 로그인 문구: %s", other.lastError)
	}
	multiHuman := judge(t, srv.URL, team(3, 2), multiNo, "겸직자", 200)
	sheetNames := func(c *client) string {
		var sh struct{ Teams []struct{ Name string } }
		c.expect(200, "GET", "/api/judging", nil, &sh)
		var names []string
		for _, tm := range sh.Teams {
			names = append(names, tm.Name)
		}
		return strings.Join(names, ",")
	}
	if got := sheetNames(multi); got != "팀03,팀04,팀05" { // 본인이 속한 AI·SW 1·2팀 모두 제외
		t.Fatalf("겸직자 AI·SW 평가표: %s", got)
	}
	if got := sheetNames(multiHuman); got != "팀01,팀03,팀04,팀05" {
		t.Fatalf("겸직자 HUMAN 평가표: %s", got)
	}

	t.Log("심사 시작 전에는 저장 불가, 평가 대상은 같은 분야 다른 팀(팀순서대로)")
	var sheet struct {
		Judging string
		Team    string
		Teams   []struct {
			ID   int64
			Name string
		}
	}
	j11.expect(200, "GET", "/api/judging", nil, &sheet)
	if len(sheet.Teams) != teamsPerField-1 || sheet.Team != "팀01" || sheet.Teams[0].Name != "팀02" || sheet.Judging != "ready" {
		t.Fatalf("평가표 이상: %+v", sheet)
	}
	j11.expect(409, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", team(1, 2)), score(30, 30, 15), nil)
	admin.expect(200, "POST", "/api/admin/judging/open", nil, nil)

	t.Log("입력 검사: 범위·정수·본인 팀·다른 분야 팀")
	evalPath := func(id int64) string { return fmt.Sprintf("/api/judging/evaluations/%d", id) }
	j11.expect(400, "PUT", evalPath(team(1, 2)), score(41, 30, 15), nil)
	j11.expect(400, "PUT", evalPath(team(1, 2)), map[string]any{"creativity": 30.5}, nil)
	j11.expect(400, "PUT", evalPath(team(1, 2)), map[string]any{"creativity": "30"}, nil)
	j11.expect(403, "PUT", evalPath(team(1, 1)), score(30, 30, 15), nil)
	j11.expect(403, "PUT", evalPath(team(2, 2)), score(30, 30, 15), nil)
	multi.expect(403, "PUT", evalPath(team(2, 2)), score(30, 30, 15), nil) // 심사단 자리는 1팀이지만 2팀에도 속함

	t.Log("명단 변경으로 심사단이 평가하던 팀의 팀원이 되면 그 점수는 지워지고 평가표에서도 빠짐")
	multi.expect(204, "PUT", evalPath(team(2, 3)), score(30, 30, 15), nil)
	var joined preview
	admin.upload(200, "/api/admin/roster/preview", rosterFile(t, joinAISW3), "", &joined)
	admin.upload(200, "/api/admin/roster/apply", rosterFile(t, joinAISW3), joined.Token, nil)
	var left int
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM evaluations e JOIN judges j ON j.id = e.judge_id WHERE j.student_no = $1`, multiNo).Scan(&left))
	if got := sheetNames(multi); left != 0 || got != "팀04,팀05" {
		t.Fatalf("겸직자 점수 %d건 남음, 평가표: %s", left, got)
	}

	t.Log("SMART 5팀 × 심사단 2명 평가 (팀 n은 50+min(n,4)점, 일부 입력 1명, 미제출 1명)")
	judges := map[int][]*client{1: {j11, j12}, 2: team2}
	for n := 3; n <= teamsPerField; n++ {
		judges[n] = []*client{
			judge(t, srv.URL, team(1, n), studentNo(1, n, 1), memberName(1, n, 1), 200),
			judge(t, srv.URL, team(1, n), studentNo(1, n, 2), memberName(1, n, 2), 200),
		}
	}
	partial, unsubmitted := j11, judges[3][0]
	for own, list := range judges {
		for _, j := range list {
			for target := 1; target <= teamsPerField; target++ {
				if target == own {
					continue
				}
				body := score(20+min(target, 4), 20, 10)
				if j == partial && target >= 4 {
					body = map[string]any{"creativity": 30, "technical": nil, "feasibility": nil}
				}
				j.expect(204, "PUT", evalPath(team(1, target)), body, nil)
			}
			if j != unsubmitted {
				j.expect(204, "POST", "/api/judging/submit", nil, nil)
			}
		}
	}

	t.Log("제출 후 수정 불가 → 관리자 제출 해제 → 다시 수정·제출")
	j11.expect(409, "PUT", evalPath(team(1, 3)), score(30, 30, 15), nil)
	admin.expect(204, "POST", fmt.Sprintf("/api/admin/judges/%d/unsubmit", judgeID(t, db, ctx, j11.studentNo)), nil, nil)
	j11.expect(204, "PUT", evalPath(team(1, 3)), score(23, 20, 10), nil)
	j11.expect(204, "POST", "/api/judging/submit", nil, nil)

	t.Log("결과: 일부 입력·미제출 제외, 평균 → 누적 총점, 공동 순위, 최대 = 다른 팀 심사단 자리 수")
	want := map[string]string{
		"팀04": "평균54 인원6/8 순위1 공동true",
		"팀05": "평균54 인원6/8 순위1 공동true",
		"팀03": "평균53 인원8/8 순위3 공동false",
		"팀02": "평균52 인원7/8 순위4 공동false",
		"팀01": "평균51 인원7/8 순위5 공동false",
	}
	got := smartResults(t, admin)
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: %s (기대: %s)", name, got[name], w)
		}
	}

	t.Log("심사단 해제: 자리와 점수가 지워지고, 해제된 사람은 로그아웃, 다른 팀원이 로그인 가능")
	admin.expect(204, "POST", fmt.Sprintf("/api/admin/judges/%d/release", judgeID(t, db, ctx, j12.studentNo)), nil, nil)
	j12.expect(401, "GET", "/api/judging", nil, nil)
	judge(t, srv.URL, team(1, 1), studentNo(1, 1, 3), memberName(1, 1, 3), 200)

	t.Log("엑셀 학번에 보이지 않는 문자가 있어도 숫자만 입력해 로그인 가능")
	judge(t, srv.URL, team(4, 1), studentNo(4, 1, 1), memberName(4, 1, 1), 200)

	t.Log("관리자 학번·이름 수정: 심사단이면 로그인·점수 유지, 새 학번으로 로그인, 같은 팀 중복 학번은 거부")
	var member11 int64
	must(t, db.QueryRow(ctx, `SELECT id FROM members WHERE student_no = $1 AND team_id = $2`, j11.studentNo, team(1, 1)).Scan(&member11))
	memberPath := fmt.Sprintf("/api/admin/members/%d", member11)
	var scoresBefore int
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM evaluations e JOIN judges j ON j.id = e.judge_id WHERE j.member_id = $1`, member11).Scan(&scoresBefore))
	admin.expect(400, "PATCH", memberPath, map[string]string{"studentNo": " ", "name": memberName(1, 1, 1)}, nil)
	admin.expect(409, "PATCH", memberPath, map[string]string{"studentNo": studentNo(1, 1, 2), "name": memberName(1, 1, 1)}, nil)
	admin.expect(204, "PATCH", memberPath, map[string]string{"studentNo": "\u202dNEW 11\u202c", "name": "고친이름"}, nil)
	var judgeNo string
	var scoresAfter int
	must(t, db.QueryRow(ctx, `SELECT student_no FROM judges WHERE member_id = $1`, member11).Scan(&judgeNo))
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM evaluations e JOIN judges j ON j.id = e.judge_id WHERE j.member_id = $1`, member11).Scan(&scoresAfter))
	if judgeNo != "NEW11" || scoresAfter != scoresBefore || scoresBefore == 0 {
		t.Fatalf("학번 수정 후 심사단 학번 %q, 점수 %d → %d건", judgeNo, scoresBefore, scoresAfter)
	}
	j11.expect(200, "GET", "/api/judging", nil, nil) // 로그인 유지
	judge(t, srv.URL, team(1, 1), "NEW11", "고친이름", 200)
	judge(t, srv.URL, team(1, 1), j11.studentNo, memberName(1, 1, 1), 401)                                                  // 옛 학번은 더 이상 안 됨
	admin.expect(204, "PATCH", memberPath, map[string]string{"studentNo": j11.studentNo, "name": memberName(1, 1, 1)}, nil) // 되돌림

	t.Log("관리자 팀원 추가·삭제: 추가한 사람은 바로 로그인, 같은 학번 중복 추가 거부, 삭제하면 심사단·로그인도 지워짐")
	addPath := fmt.Sprintf("/api/admin/teams/%d/members", team(4, 2))
	newMember := map[string]string{"studentNo": "NEW01", "name": "추가학생"}
	admin.expect(204, "POST", addPath, newMember, nil)
	admin.expect(409, "POST", addPath, newMember, nil)
	admin.expect(404, "POST", "/api/admin/teams/999999/members", newMember, nil)
	added := judge(t, srv.URL, team(4, 2), "NEW01", "추가학생", 200)
	var addedID int64
	must(t, db.QueryRow(ctx, `SELECT id FROM members WHERE student_no = 'NEW01'`).Scan(&addedID))
	admin.expect(204, "DELETE", fmt.Sprintf("/api/admin/members/%d", addedID), nil, nil)
	admin.expect(404, "DELETE", fmt.Sprintf("/api/admin/members/%d", addedID), nil, nil)
	added.expect(401, "GET", "/api/judging", nil, nil)
	var leftJudges int
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM judges WHERE student_no = 'NEW01'`).Scan(&leftJudges))
	if leftJudges != 0 {
		t.Fatalf("삭제한 팀원의 심사단 자리가 남음")
	}

	t.Log("온라인 투표: 시작 전 불가 → 시작 → 정상 → 같은 학번 거부 → 잘못된 선택 거부 → 종료 후 다시 시작")
	public := &client{t: t, base: srv.URL}
	ballot := func(no string, pick func(field int) []int64) map[string]any {
		var choices []map[string]any
		for i, f := range opts.Fields {
			choices = append(choices, map[string]any{"fieldId": f.ID, "teamIds": pick(i)})
		}
		return map[string]any{"studentNo": no, "name": "투표자", "departmentId": opts.Fields[0].Departments[0].ID, "choices": choices}
	}
	normal := func(i int) []int64 {
		ts := opts.Fields[i].Teams
		return []int64{ts[0].ID, ts[1].ID, ts[2].ID}
	}
	public.expect(409, "POST", "/api/vote", ballot("V001", normal), nil)
	admin.expect(200, "POST", "/api/admin/voting/open", nil, nil)
	public.expect(204, "POST", "/api/vote", ballot("V001", normal), nil)
	public.expect(204, "POST", "/api/vote", ballot("V002", normal), nil)
	public.expect(409, "POST", "/api/vote", ballot(" V001 ", normal), nil)
	for _, no := range []string{"v001", "V 001", "V-001", "Ｖ００１"} { // 표기만 바꾼 같은 학번
		public.expect(409, "POST", "/api/vote", ballot(no, normal), nil)
	}
	renamed := ballot("V001", normal)
	renamed["name"] = "다른이름"
	public.expect(409, "POST", "/api/vote", renamed, nil) // 이름을 바꿔도 같은 학번이면 거부
	public.expect(400, "POST", "/api/vote", ballot("V003", func(i int) []int64 { ids := normal(i); ids[2] = ids[0]; return ids }), nil)
	public.expect(400, "POST", "/api/vote", ballot("V004", func(i int) []int64 { return normal((i + 1) % len(opts.Fields)) }), nil)
	staff := ballot("S001", normal)
	delete(staff, "departmentId")
	staff["voterType"] = "staff"
	public.expect(400, "POST", "/api/vote", staff, nil) // 교직원은 부서 필수
	staff["organization"] = "교무처"
	public.expect(204, "POST", "/api/vote", staff, nil) // 교직원: 학과 없이 부서·사번·이름으로 투표
	public.expect(409, "POST", "/api/vote", staff, nil) // 같은 사번 다시 투표 불가
	staff["studentNo"] = "s 001"
	public.expect(409, "POST", "/api/vote", staff, nil) // 띄어쓰기·소문자만 다른 사번도 불가
	staff["studentNo"], staff["departmentId"] = "S002", opts.Fields[0].Departments[0].ID
	public.expect(400, "POST", "/api/vote", staff, nil) // 교직원은 학과를 고를 수 없음
	industry := ballot("", normal)
	delete(industry, "departmentId")
	delete(industry, "studentNo")
	industry["voterType"], industry["organization"], industry["name"] = "industry", "한빛기술", "김담당"
	public.expect(204, "POST", "/api/vote", industry, nil) // 산업체: 업체명·성명만
	public.expect(409, "POST", "/api/vote", industry, nil) // 같은 업체명+성명은 다시 불가
	industry["organization"], industry["name"] = " 한빛  기술 ", "김 담당"
	public.expect(409, "POST", "/api/vote", industry, nil) // 띄어쓰기만 다른 업체명·성명도 불가
	industry["organization"] = "한빛기술"
	industry["name"] = "이담당"
	public.expect(204, "POST", "/api/vote", industry, nil) // 같은 업체의 다른 사람은 가능
	industry["studentNo"] = "X1"
	public.expect(400, "POST", "/api/vote", industry, nil) // 산업체는 학번을 넣지 않음

	t.Log("내 투표 확인: 번호+성명 맞으면 시각, 성명이 다르면 '다른 성명' 표시만, 없으면 미투표")
	checkVote := func(body map[string]string) map[string]any {
		var out map[string]any
		public.expect(200, "POST", "/api/vote/check", body, &out)
		return out
	}
	if got := checkVote(map[string]string{"voterType": "student", "studentNo": "v 001", "name": " 투표자 "}); got["voted"] != true || got["at"] == nil {
		t.Fatalf("본인 확인: %v", got)
	}
	if got := checkVote(map[string]string{"voterType": "student", "studentNo": "V001", "name": "남"}); got["nameMismatch"] != true || got["at"] != nil {
		t.Fatalf("다른 성명: %v", got)
	}
	if got := checkVote(map[string]string{"voterType": "staff", "studentNo": "S-001", "name": "투표자"}); got["voted"] != true {
		t.Fatalf("교직원 확인: %v", got)
	}
	if got := checkVote(map[string]string{"voterType": "industry", "organization": "한빛 기술", "name": "김 담당"}); got["voted"] != true {
		t.Fatalf("산업체 확인: %v", got)
	}
	if got := checkVote(map[string]string{"voterType": "student", "studentNo": "V999", "name": "투표자"}); got["voted"] != false {
		t.Fatalf("미투표: %v", got)
	}
	public.expect(400, "POST", "/api/vote/check", map[string]string{"voterType": "student", "studentNo": "V001"}, nil)

	t.Log("관리자 투표자 찾기: 학번(표기 차이 무시)·업체명·이름 일부, 없으면 빈 목록, 관리자만")
	findVoters := func(q string) []map[string]string {
		var out []map[string]string
		admin.expect(200, "GET", "/api/admin/voting/voters?q="+neturl.QueryEscape(q), nil, &out)
		return out
	}
	if got := findVoters("v-001"); len(got) != 1 || got[0]["id"] != "V001" || got[0]["at"] == "" {
		t.Fatalf("학번으로 찾기: %v", got)
	}
	if got := findVoters("한빛 기술"); len(got) != 2 || got[0]["group"] != "산업체" {
		t.Fatalf("업체명으로 찾기: %v", got)
	}
	if got := findVoters("이담"); len(got) != 1 || got[0]["name"] != "이담당" {
		t.Fatalf("이름으로 찾기: %v", got)
	}
	if got := findVoters("없는사람"); len(got) != 0 {
		t.Fatalf("없는 사람: %v", got)
	}
	admin.expect(400, "GET", "/api/admin/voting/voters?q=", nil, nil)
	public.expect(401, "GET", "/api/admin/voting/voters?q=V001", nil, nil)
	noDept := ballot("V009", normal)
	delete(noDept, "departmentId")
	public.expect(400, "POST", "/api/vote", noDept, nil) // 학생은 학과 필수
	admin.expect(200, "POST", "/api/admin/voting/close", nil, nil)
	public.expect(409, "POST", "/api/vote", ballot("V005", normal), nil)
	admin.expect(200, "POST", "/api/admin/voting/open", nil, nil)
	public.expect(204, "POST", "/api/vote", ballot("V005", normal), nil)
	// 팀 4(1위 1표 = 3점)는 1위 표가 있어도, 1위 표 없이 2위 7표(14점)인 팀 2보다 아래여야 한다
	public.expect(204, "POST", "/api/vote", ballot("V006", func(i int) []int64 {
		ts := opts.Fields[i].Teams
		return []int64{ts[3].ID, ts[1].ID, ts[0].ID}
	}), nil)
	var votes struct {
		Voters int64
		Teams  []struct {
			FieldID, TeamID, First, Second, Third, Score, Rank int64
		}
	}
	admin.expect(200, "GET", "/api/admin/voting/results", nil, &votes)
	f0 := opts.Fields[0].Teams
	rankOf := map[int64]int64{}
	for _, tv := range votes.Teams {
		if tv.Score != 3*tv.First+2*tv.Second+tv.Third {
			t.Fatalf("점수 계산 이상: %+v", tv)
		}
		rankOf[tv.TeamID] = tv.Rank
	}
	if votes.Voters != 7 || votes.Teams[0].TeamID != f0[0].ID || votes.Teams[0].Score != 19 || votes.Teams[0].Rank != 1 ||
		rankOf[f0[1].ID] != 2 || rankOf[f0[2].ID] != 3 || rankOf[f0[3].ID] != 4 {
		t.Fatalf("투표 집계 이상(점수순): voters=%d %+v", votes.Voters, votes.Teams[:4])
	}

	t.Log("결과 확정: 종료 전 불가 → 종료 → 새 심사단 불가 → 확정 → 명단·초기화·해제·재시작 잠김 → 해제 → 재시작")
	admin.expect(409, "POST", "/api/admin/results/finalize", nil, nil)
	admin.expect(200, "POST", "/api/admin/judging/close", nil, nil)
	judge(t, srv.URL, team(3, 1), studentNo(3, 1, 1), memberName(3, 1, 1), 409)
	admin.expect(200, "POST", "/api/admin/results/finalize", nil, nil)
	admin.upload(409, "/api/admin/roster/apply", file, pv.Token, nil)
	admin.expect(409, "POST", "/api/admin/judging/reset", map[string]any{}, nil)
	admin.expect(409, "POST", fmt.Sprintf("/api/admin/judges/%d/release", judgeID(t, db, ctx, j11.studentNo)), nil, nil)
	admin.expect(409, "POST", "/api/admin/judging/open", nil, nil)
	admin.expect(200, "POST", "/api/admin/results/unfinalize", nil, nil)
	admin.expect(200, "POST", "/api/admin/judging/open", nil, nil)

	t.Log("내려받기: 엑셀·PDF")
	for _, path := range []string{"/api/admin/results/export/xlsx", "/api/admin/results/export/pdf",
		"/api/admin/voting/export/xlsx?part=results&part=voters", "/api/admin/voting/export/pdf?part=results&part=voters",
		"/api/admin/roster/template.xlsx"} {
		if b := admin.expect(200, "GET", path, nil, nil); len(b) < 1000 {
			t.Fatalf("%s 파일이 너무 작음: %d바이트", path, len(b))
		}
	}

	t.Log("투표 내보내기 선택: 투표자 명단만 / 학부 하나만 / 아무것도 안 고름")
	sheetsOf := func(path string) []string {
		x, err := excelize.OpenReader(bytes.NewReader(admin.expect(200, "GET", path, nil, nil)))
		must(t, err)
		return x.GetSheetList()
	}
	if got := sheetsOf("/api/admin/voting/export/xlsx?part=voters"); strings.Join(got, ",") != "투표자 명단" {
		t.Fatalf("명단만 내보내기 시트: %v", got)
	}
	for path, want := range map[string]string{ // 결과 엑셀: 학부, 학과(DB 이름), 팀 순서로 시작
		"/api/admin/results/export/xlsx":                     "학부,학과,팀,평균,순위,누적 총점,평가 인원|SMART,기계공학과",
		"/api/admin/voting/export/xlsx?part=results&field=4": "학부,학과,팀,순위,점수,1위 표,2위 표,3위 표,표 합계|ART,패션리빙디자인과",
	} {
		x, err := excelize.OpenReader(bytes.NewReader(admin.expect(200, "GET", path, nil, nil)))
		must(t, err)
		sheet := "SMART"
		if strings.Contains(path, "field=4") {
			sheet = "ART"
		}
		rows, err := x.GetRows(sheet)
		must(t, err)
		if got := strings.Join(rows[0], ",") + "|" + strings.Join(rows[1][:2], ","); got != want {
			t.Fatalf("%s 열 이상: %s", path, got)
		}
	}
	vx, err := excelize.OpenReader(bytes.NewReader(admin.expect(200, "GET", "/api/admin/voting/export/xlsx?part=voters", nil, nil)))
	must(t, err)
	vrows, err := vx.GetRows("투표자 명단")
	must(t, err)
	if !slices.ContainsFunc(vrows, func(r []string) bool {
		return len(r) > 3 && r[0] == "S001" && r[2] == "교직원" && r[3] == "교무처"
	}) {
		t.Fatalf("투표자 명단에 교직원 부서가 없음: %v", vrows[:min(4, len(vrows))])
	}
	if got := sheetsOf(fmt.Sprintf("/api/admin/voting/export/xlsx?part=results&field=%d", opts.Fields[2].ID)); strings.Join(got, ",") != "HUMAN" {
		t.Fatalf("HUMAN만 내보내기 시트: %v", got)
	}
	admin.expect(400, "GET", "/api/admin/voting/export/xlsx", nil, nil)

	var submitted int
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM judges WHERE submitted_at IS NOT NULL`).Scan(&submitted))
	public.expect(404, "GET", "/api/admin/voting/raffle", nil, nil) // 경품 추첨용 내려받기는 없앰

	t.Log("심사단 명단: 투표자 명단과 같은 양식, 제출한 심사단만")
	jx, err := excelize.OpenReader(bytes.NewReader(admin.expect(200, "GET", "/api/admin/results/judges/xlsx", nil, nil)))
	must(t, err)
	jrows, err := jx.GetRows("심사단 명단")
	must(t, err)
	if strings.Join(jrows[0], ",") != "학번,이름,소속,학과,팀,제출 시각" || len(jrows) != submitted+1 ||
		slices.ContainsFunc(jrows, func(r []string) bool { return r[0] == unsubmitted.studentNo }) {
		t.Fatalf("심사단 명단 이상: %d줄 / 제출 %d명", len(jrows)-1, submitted)
	}
	admin.expect(200, "GET", "/api/admin/results/judges/pdf", nil, nil)
	public.expect(401, "GET", "/api/admin/results/judges/xlsx", nil, nil)

	t.Log("명단 재업로드: 심사단인 팀원이 빠지면 심사단 해제로 표시")
	removed := studentNo(1, 3, 1)
	smaller := rosterFile(t, func(rows [][]any) [][]any {
		var out [][]any
		for _, r := range joinAISW3(rows) {
			if r[5] != removed {
				out = append(out, r)
			}
		}
		return out
	})
	var re preview
	admin.upload(200, "/api/admin/roster/preview", smaller, "", &re)
	if len(re.Diff.Members) != 1 || re.Diff.Members[0]["action"] != "remove" || re.Diff.Members[0]["judgeRemoved"] != true {
		t.Fatalf("재업로드 비교 이상: %+v", re.Diff.Members)
	}

	t.Log("감사 로그·백업 기록")
	var audits, backups int
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM audit_logs`).Scan(&audits))
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM backups`).Scan(&backups))
	entries, _ := os.ReadDir(cfg.BackupDir)
	if audits < 60 || backups < 5 || len(entries) != backups {
		t.Fatalf("감사 로그 %d건, 백업 기록 %d건, 백업 파일 %d개", audits, backups, len(entries))
	}
}

// --- 도우미 ---

// joinAISW3은 겸직자를 AI·SW 3팀에도 넣는다 (명단 재업로드 시험용).
func joinAISW3(rows [][]any) [][]any {
	return append(rows, []any{fieldNames[1], fieldDepts[1][0], "팀03", "과제", "겸직자", multiNo, teamsPerField + 3})
}

type preview struct {
	Problems []string
	Warnings []string
	Diff     struct{ Teams, Members []map[string]any }
	Token    string
}

type options struct {
	Fields []struct {
		ID          int64
		Name        string
		Departments []struct {
			ID   int64
			Name string
		}
		Teams []struct {
			ID           int64
			Name         string
			DepartmentID *int64
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func resetDatabase(t *testing.T, ctx context.Context, db *pgxpool.Pool) {
	var name string
	must(t, db.QueryRow(ctx, `SELECT current_database()`).Scan(&name))
	if !strings.HasSuffix(name, "_test") {
		t.Fatalf("테스트 DB 이름은 _test로 끝나야 합니다 (현재: %s)", name)
	}
	schema, err := os.ReadFile("../../../db/schema.sql")
	must(t, err)
	_, err = db.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`)
	must(t, err)
	_, err = db.Exec(ctx, string(schema))
	must(t, err)
}

func studentNo(field, team, member int) string {
	return fmt.Sprintf("2026%d%02d%d", field, team, member)
}

func memberName(field, team, member int) string {
	return fmt.Sprintf("학생%d-%d-%d", field, team, member)
}

// rosterFile은 실제 명단과 같은 열의 엑셀을 만든다: 분야마다 5팀 × 4명, ART 5팀은 1명, 겸직자 1명.
// edit로 행을 바꿀 수 있다 (열: 학부, 학과, 팀명, 과제명, 팀원, 학번, 팀순서).
func rosterFile(t *testing.T, edit func([][]any) [][]any) []byte {
	var rows [][]any
	order := 0
	for f, field := range fieldNames {
		for n := 1; n <= teamsPerField; n++ {
			order++
			members := 4
			if f == 3 && n == teamsPerField {
				members = 1
			}
			for m := 1; m <= members; m++ {
				no := studentNo(f+1, n, m)
				if f == 3 && n == 1 && m == 1 {
					no = "\u202d" + no + "\u202c" // 실제 명단처럼 학번 앞뒤에 보이지 않는 글자 방향 문자
				}
				rows = append(rows, []any{field, fieldDepts[f][0], fmt.Sprintf("팀%02d", n), "과제", memberName(f+1, n, m), no, order})
			}
			if (f == 1 && n <= 2) || (f == 2 && n == 2) {
				rows = append(rows, []any{field, fieldDepts[f][0], fmt.Sprintf("팀%02d", n), "과제", "겸직자", multiNo, order})
			}
		}
	}
	if edit != nil {
		rows = edit(rows)
	}
	x := excelize.NewFile()
	header := []any{"학부", "학과", "팀명", "과제명", "팀원", "학번", "팀순서"}
	must(t, x.SetSheetRow("Sheet1", "A1", &header))
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+2)
		must(t, x.SetSheetRow("Sheet1", cell, &r))
	}
	var buf bytes.Buffer
	must(t, x.Write(&buf))
	return buf.Bytes()
}

func score(c, t, f int) map[string]any {
	return map[string]any{"creativity": c, "technical": t, "feasibility": f}
}

func smartResults(t *testing.T, admin *client) map[string]string {
	var res struct {
		Teams []struct {
			FieldID, Count, MaxCount, Rank int64
			TeamName                       string
			Average                        *float64
			Tied                           bool
		}
	}
	admin.expect(200, "GET", "/api/admin/results", nil, &res)
	got := map[string]string{}
	for _, r := range res.Teams {
		if r.FieldID == 1 && r.Average != nil {
			got[r.TeamName] = fmt.Sprintf("평균%.0f 인원%d/%d 순위%d 공동%v", *r.Average, r.Count, r.MaxCount, r.Rank, r.Tied)
		}
	}
	return got
}

func judgeID(t *testing.T, db *pgxpool.Pool, ctx context.Context, no string) int64 {
	var id int64
	must(t, db.QueryRow(ctx, `SELECT id FROM judges WHERE student_no = $1`, no).Scan(&id))
	return id
}

type client struct {
	t         *testing.T
	base      string
	session   struct{ Token string }
	studentNo string
	status    int
	lastError string
}

// judgeTry는 심사단 로그인을 시도한다 (여러 고루틴에서 동시에 부를 수 있게 t를 쓰지 않는다).
func judgeTry(base string, teamID int64, no, name string) *client {
	c := &client{base: base, studentNo: no}
	b, _ := json.Marshal(map[string]any{"teamId": teamID, "studentNo": no, "name": name})
	resp, err := http.Post(base+"/api/auth/judge", "application/json", bytes.NewReader(b))
	if err != nil {
		c.lastError = err.Error()
		return c
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out struct{ Token, Error string }
	_ = json.Unmarshal(body, &out)
	c.status, c.session.Token, c.lastError = resp.StatusCode, out.Token, out.Error
	return c
}

func judge(t *testing.T, base string, teamID int64, no, name string, want int) *client {
	t.Helper()
	c := judgeTry(base, teamID, no, name)
	c.t = t
	if c.status != want {
		t.Fatalf("심사단 로그인 %s: 상태 %d (기대 %d) %s", no, c.status, want, c.lastError)
	}
	return c
}

func (c *client) send(req *http.Request, want int, out any) []byte {
	c.t.Helper()
	if c.session.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.session.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	must(c.t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		c.t.Fatalf("%s %s: 상태 %d (기대 %d) %s", req.Method, req.URL.Path, resp.StatusCode, want, body)
	}
	if out != nil {
		must(c.t, json.Unmarshal(body, out))
	}
	return body
}

func (c *client) expect(want int, method, path string, body, out any) []byte {
	c.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.base+path, r)
	return c.send(req, want, out)
}

func (c *client) upload(want int, path string, file []byte, token string, out any) {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "roster.xlsx")
	_, _ = fw.Write(file)
	if token != "" {
		_ = mw.WriteField("token", token)
	}
	_ = mw.Close()
	req, _ := http.NewRequest("POST", c.base+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	c.send(req, want, out)
}
