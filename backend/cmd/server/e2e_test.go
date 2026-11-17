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
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuri/excelize/v2"

	"simsa/internal/config"
)

const (
	testAdminPassword = "test-admin-pw"
	teamsPerField     = 5
	multiNo           = "MULTI01" // 두 팀(SMART 3팀, AI·SW 1팀)에 이름이 있는 사람
)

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
	handler, err := newHandler(ctx, db, cfg)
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

	t.Log("한 사람 한 팀: AI·SW 1팀으로 심사단이 되면 SMART 3팀으로는 로그인 불가")
	judge(t, srv.URL, team(2, 1), multiNo, "겸직자", 200)
	other := judge(t, srv.URL, team(1, 3), multiNo, "겸직자", 409)
	if !strings.Contains(other.lastError, "이미 다른 팀 소속") {
		t.Fatalf("다른 팀 로그인 문구: %s", other.lastError)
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
	public.expect(400, "POST", "/api/vote", ballot("V003", func(i int) []int64 { ids := normal(i); ids[2] = ids[0]; return ids }), nil)
	public.expect(400, "POST", "/api/vote", ballot("V004", func(i int) []int64 { return normal((i + 1) % len(opts.Fields)) }), nil)
	staff := ballot("S001", normal)
	delete(staff, "departmentId")
	staff["voterType"] = "staff"
	public.expect(400, "POST", "/api/vote", staff, nil) // 교직원은 부서 필수
	staff["organization"] = "교무처"
	public.expect(204, "POST", "/api/vote", staff, nil) // 교직원: 학과 없이 부서·사번·이름으로 투표
	public.expect(409, "POST", "/api/vote", staff, nil) // 같은 사번 다시 투표 불가
	staff["studentNo"], staff["departmentId"] = "S002", opts.Fields[0].Departments[0].ID
	public.expect(400, "POST", "/api/vote", staff, nil) // 교직원은 학과를 고를 수 없음
	industry := ballot("", normal)
	delete(industry, "departmentId")
	delete(industry, "studentNo")
	industry["voterType"], industry["organization"], industry["name"] = "industry", "한빛기술", "김담당"
	public.expect(204, "POST", "/api/vote", industry, nil) // 산업체: 업체명·성명만
	public.expect(409, "POST", "/api/vote", industry, nil) // 같은 업체명+성명은 다시 불가
	industry["name"] = "이담당"
	public.expect(204, "POST", "/api/vote", industry, nil) // 같은 업체의 다른 사람은 가능
	industry["studentNo"] = "X1"
	public.expect(400, "POST", "/api/vote", industry, nil) // 산업체는 학번을 넣지 않음
	noDept := ballot("V009", normal)
	delete(noDept, "departmentId")
	public.expect(400, "POST", "/api/vote", noDept, nil) // 학생은 학과 필수
	admin.expect(200, "POST", "/api/admin/voting/close", nil, nil)
	public.expect(409, "POST", "/api/vote", ballot("V005", normal), nil)
	admin.expect(200, "POST", "/api/admin/voting/open", nil, nil)
	public.expect(204, "POST", "/api/vote", ballot("V005", normal), nil)
	var votes struct {
		Voters int64
		Teams  []struct{ First, Second, Rank int64 }
	}
	admin.expect(200, "GET", "/api/admin/voting/results", nil, &votes)
	if votes.Voters != 6 || votes.Teams[0].First != 6 || votes.Teams[0].Rank != 1 || votes.Teams[1].Second != 6 {
		t.Fatalf("투표 집계 이상: voters=%d %+v", votes.Voters, votes.Teams[:3])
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
		"/api/admin/voting/export/xlsx?part=results&field=4": "학부,학과,팀,순위,1위 표,2위 표,3위 표,합계|ART,패션리빙디자인과",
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

	t.Log("명단 재업로드: 심사단인 팀원이 빠지면 심사단 해제로 표시")
	removed := studentNo(1, 3, 1)
	smaller := rosterFile(t, func(rows [][]any) [][]any {
		var out [][]any
		for _, r := range rows {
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
				rows = append(rows, []any{field, fieldDepts[f][0], fmt.Sprintf("팀%02d", n), "과제", memberName(f+1, n, m), studentNo(f+1, n, m), order})
			}
			if (f == 0 && n == 3) || (f == 1 && n == 1) {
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
