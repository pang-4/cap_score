package main

// 통합 테스트: 실제 규모(4개 분야 × 20팀 × 2명)로 명단 등록 → 심사 → 결과 → 투표 → 확정까지 확인한다.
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
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuri/excelize/v2"

	"simsa/internal/config"
)

const testAdminPassword = "test-admin-pw"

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
	admin.login("admin", testAdminPassword)

	t.Log("명단 양식 다운로드")
	body := admin.expect(200, "GET", "/api/admin/roster/template.xlsx", nil, nil)
	f, err := excelize.OpenReader(bytes.NewReader(body))
	must(t, err)
	header, _ := f.GetRows("명단")
	if strings.Join(header[0], ",") != "팀,작품 이름,학번,성명" {
		t.Fatalf("양식 제목 줄이 다름: %v", header[0])
	}

	t.Log("분야 4개 명단 등록 (미리보기 → 승인)")
	for field := 1; field <= 4; field++ {
		var preview struct {
			Problems []string
			Diff     struct{ Teams, Students []map[string]any }
			Token    string
		}
		file := rosterFile(t, field, 20)
		admin.upload(200, fmt.Sprintf("/api/admin/fields/%d/roster/preview", field), file, "", &preview)
		if len(preview.Problems) > 0 || len(preview.Diff.Teams) != 20 || len(preview.Diff.Students) != 40 || preview.Token == "" {
			t.Fatalf("분야 %d 미리보기 이상: %+v", field, preview)
		}
		admin.upload(409, fmt.Sprintf("/api/admin/fields/%d/roster/apply", field), file, "wrong-token", nil)
		admin.upload(200, fmt.Sprintf("/api/admin/fields/%d/roster/apply", field), file, preview.Token, nil)
	}

	t.Log("잘못된 명단은 문제 목록이 나오고 승인 불가")
	var bad struct {
		Problems []string
		Token    string
	}
	admin.upload(200, "/api/admin/fields/1/roster/preview", rosterFile(t, 2, 19), "", &bad)
	if len(bad.Problems) == 0 || bad.Token != "" {
		t.Fatalf("잘못된 명단을 통과시킴: %+v", bad)
	}

	t.Log("심사 시작 전에는 점수 저장 불가, 첫 로그인은 비밀번호 변경부터")
	first := newStudent(t, srv.URL, studentNo(1, 1, 1))
	first.expect(403, "GET", "/api/judging", nil, nil)
	first.changePassword()
	var sheet struct {
		Judging string
		Teams   []struct{ ID int64 }
	}
	first.expect(200, "GET", "/api/judging", nil, &sheet)
	if len(sheet.Teams) != 19 || sheet.Judging != "ready" {
		t.Fatalf("평가 대상이 19팀이 아님: %+v", sheet)
	}
	first.expect(409, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", sheet.Teams[0].ID), score(30, 30, 15), nil)

	admin.expect(200, "POST", "/api/admin/judging/open", nil, nil)
	admin.expect(409, "POST", "/api/admin/judging/open", nil, nil)

	t.Log("입력 검사: 범위·정수·본인 팀·다른 분야 팀")
	teams := teamIDs(t, db, ctx)
	own, other := teams[1][1], teams[2][1]
	first.expect(400, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", teams[1][2]), score(41, 30, 15), nil)
	first.expect(400, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", teams[1][2]), map[string]any{"creativity": 30.5}, nil)
	first.expect(400, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", teams[1][2]), map[string]any{"creativity": "30"}, nil)
	first.expect(403, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", own), score(30, 30, 15), nil)
	first.expect(403, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", other), score(30, 30, 15), nil)

	t.Log("분야 1의 40명 전원 평가 (팀 j는 50+min(j,18)점, 일부 입력 1건, 미제출 1명)")
	partialNo, unsubmittedNo := studentNo(1, 1, 1), studentNo(1, 2, 1)
	for team := 1; team <= 20; team++ {
		for member := 1; member <= 2; member++ {
			no := studentNo(1, team, member)
			s := first
			if no != first.username {
				s = newStudent(t, srv.URL, no)
				s.changePassword()
			}
			for target := 1; target <= 20; target++ {
				if target == team {
					continue
				}
				body := score(20+min(target, 18), 20, 10)
				if no == partialNo && target == 20 {
					body = map[string]any{"creativity": 30, "technical": nil, "feasibility": nil}
				}
				s.expect(204, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", teams[1][target]), body, nil)
			}
			if no != unsubmittedNo {
				s.expect(204, "POST", "/api/judging/submit", nil, nil)
			}
		}
	}

	t.Log("제출 후 수정 불가 → 관리자 제출 해제 → 다시 수정·제출")
	first.expect(409, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", teams[1][3]), score(30, 30, 15), nil)
	admin.expect(204, "POST", fmt.Sprintf("/api/admin/students/%d/unsubmit", studentID(t, db, ctx, first.username)), nil, nil)
	first.expect(204, "PUT", fmt.Sprintf("/api/judging/evaluations/%d", teams[1][3]), score(20+3, 20, 10), nil)
	first.expect(204, "POST", "/api/judging/submit", nil, nil)

	t.Log("결과: 일부 입력·미제출 제외, 평균 → 누적 총점, 공동 순위")
	var res struct {
		Teams []struct {
			FieldID, Count, MaxCount, Rank, Total int64
			TeamName                              string
			Average                               *float64
			Tied                                  bool
		}
	}
	admin.expect(200, "GET", "/api/admin/results", nil, &res)
	got := map[string]string{}
	for _, r := range res.Teams {
		if r.FieldID == 1 && r.Average != nil {
			got[r.TeamName] = fmt.Sprintf("평균%.0f 인원%d/%d 순위%d 공동%v", *r.Average, r.Count, r.MaxCount, r.Rank, r.Tied)
		}
	}
	want := map[string]string{
		"팀18": "평균68 인원37/38 순위1 공동true",
		"팀19": "평균68 인원37/38 순위1 공동true",
		"팀20": "평균68 인원36/38 순위3 공동false",
		"팀17": "평균67 인원37/38 순위4 공동false",
		"팀02": "평균52 인원38/38 순위19 공동false",
	}
	for team, w := range want {
		if got[team] != w {
			t.Errorf("%s: %s (기대: %s)", team, got[team], w)
		}
	}

	t.Log("온라인 투표: 시작 전 불가 → 시작 → 정상 투표 → 같은 학번 거부 → 잘못된 선택 거부")
	public := &client{t: t, base: srv.URL}
	var opts struct {
		Fields []struct {
			ID          int64
			Departments []struct{ ID int64 }
			Teams       []struct{ ID int64 }
		}
	}
	public.expect(200, "GET", "/api/vote/options", nil, &opts)
	ballot := func(no string, pick func(field int) []int64) map[string]any {
		var choices []map[string]any
		for i, f := range opts.Fields {
			choices = append(choices, map[string]any{"fieldId": f.ID, "teamIds": pick(i)})
		}
		return map[string]any{"studentNo": no, "name": "투표자", "departmentId": opts.Fields[0].Departments[0].ID, "choices": choices}
	}
	normal := func(i int) []int64 {
		t := opts.Fields[i].Teams
		return []int64{t[0].ID, t[1].ID, t[2].ID}
	}
	public.expect(409, "POST", "/api/vote", ballot("V001", normal), nil)
	admin.expect(200, "POST", "/api/admin/voting/open", nil, nil)
	public.expect(204, "POST", "/api/vote", ballot("V001", normal), nil)
	public.expect(204, "POST", "/api/vote", ballot("V002", normal), nil)
	public.expect(409, "POST", "/api/vote", ballot(" V001 ", normal), nil)
	public.expect(400, "POST", "/api/vote", ballot("V003", func(i int) []int64 {
		ids := normal(i)
		ids[2] = ids[0]
		return ids
	}), nil)
	public.expect(400, "POST", "/api/vote", ballot("V004", func(i int) []int64 {
		return normal((i + 1) % len(opts.Fields)) // 다른 학부 작품
	}), nil)
	partial := ballot("V005", normal)
	partial["choices"] = partial["choices"].([]map[string]any)[:3]
	public.expect(400, "POST", "/api/vote", partial, nil)

	var votes struct {
		Voters int64
		Teams  []struct{ First, Second, Third, Rank int64 }
	}
	admin.expect(200, "GET", "/api/admin/voting/results", nil, &votes)
	if votes.Voters != 2 || votes.Teams[0].First != 2 || votes.Teams[0].Rank != 1 || votes.Teams[1].Second != 2 {
		t.Fatalf("투표 집계 이상: voters=%d first=%+v", votes.Voters, votes.Teams[:3])
	}

	t.Log("결과 확정: 심사 종료 전 불가 → 종료 후 확정 → 명단·초기화 잠김 → 해제")
	admin.expect(409, "POST", "/api/admin/results/finalize", nil, nil)
	admin.expect(200, "POST", "/api/admin/judging/close", nil, nil)
	first.expect(409, "POST", "/api/judging/submit", nil, nil)
	admin.expect(200, "POST", "/api/admin/results/finalize", nil, nil)
	admin.upload(409, "/api/admin/fields/1/roster/apply", rosterFile(t, 1, 20), "x", nil)
	admin.expect(409, "POST", "/api/admin/judging/reset", map[string]any{}, nil)
	admin.expect(200, "POST", "/api/admin/results/unfinalize", nil, nil)

	t.Log("내려받기: 엑셀·PDF")
	for _, path := range []string{"/api/admin/results/export/xlsx", "/api/admin/results/export/pdf",
		"/api/admin/voting/export/xlsx", "/api/admin/voting/export/pdf"} {
		if b := admin.expect(200, "GET", path, nil, nil); len(b) < 1000 {
			t.Fatalf("%s 파일이 너무 작음: %d바이트", path, len(b))
		}
	}

	t.Log("심사자 교체: 학번이 바뀌면 점수 삭제 + 비밀번호 초기화")
	id := studentID(t, db, ctx, studentNo(1, 5, 1))
	admin.expect(204, "PATCH", fmt.Sprintf("/api/admin/students/%d", id),
		map[string]any{"studentNo": "NEW001", "name": "새학생", "teamId": teams[1][5]}, nil)
	var evals int
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM evaluations WHERE student_id = $1`, id).Scan(&evals))
	replaced := newStudent(t, srv.URL, "NEW001")
	replaced.expect(403, "GET", "/api/judging", nil, nil) // 비밀번호부터 바꿔야 함
	if evals != 0 {
		t.Fatalf("교체된 학생의 점수가 남아 있음: %d건", evals)
	}

	t.Log("감사 로그·백업 기록")
	var audits, backups int
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM audit_logs`).Scan(&audits))
	must(t, db.QueryRow(ctx, `SELECT count(*) FROM backups`).Scan(&backups))
	entries, _ := os.ReadDir(cfg.BackupDir)
	if audits < 800 || backups < 8 || len(entries) != backups {
		t.Fatalf("감사 로그 %d건, 백업 기록 %d건, 백업 파일 %d개", audits, backups, len(entries))
	}
}

// --- 도우미 ---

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

func rosterFile(t *testing.T, field, teams int) []byte {
	f := excelize.NewFile()
	rows := [][]any{{"팀", "작품 이름", "학번", "성명"}}
	for team := 1; team <= teams; team++ {
		for member := 1; member <= 2; member++ {
			rows = append(rows, []any{fmt.Sprintf("팀%02d", team), fmt.Sprintf("작품%d-%d", field, team),
				studentNo(field, team, member), fmt.Sprintf("학생%d-%d-%d", field, team, member)})
		}
	}
	for i, r := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		must(t, f.SetSheetRow("Sheet1", cell, &r))
	}
	var buf bytes.Buffer
	must(t, f.Write(&buf))
	return buf.Bytes()
}

func score(c, t, f int) map[string]any {
	return map[string]any{"creativity": c, "technical": t, "feasibility": f}
}

// teamIDs[분야][팀 번호] = 팀 id
func teamIDs(t *testing.T, db *pgxpool.Pool, ctx context.Context) map[int]map[int]int64 {
	rows, err := db.Query(ctx, `SELECT field_id, name, id FROM teams`)
	must(t, err)
	defer rows.Close()
	out := map[int]map[int]int64{}
	for rows.Next() {
		var field int
		var name string
		var id int64
		must(t, rows.Scan(&field, &name, &id))
		var n int
		fmt.Sscanf(name, "팀%d", &n)
		if out[field] == nil {
			out[field] = map[int]int64{}
		}
		out[field][n] = id
	}
	return out
}

func studentID(t *testing.T, db *pgxpool.Pool, ctx context.Context, no string) int64 {
	var id int64
	must(t, db.QueryRow(ctx, `SELECT id FROM students WHERE student_no = $1`, no).Scan(&id))
	return id
}

type client struct {
	t        *testing.T
	base     string
	token    string
	username string
	password string
}

func newStudent(t *testing.T, base, no string) *client {
	c := &client{t: t, base: base}
	c.login(no, "1111")
	return c
}

func (c *client) login(username, password string) {
	var resp struct{ Token string }
	c.expect(200, "POST", "/api/auth/login", map[string]string{"username": username, "password": password}, &resp)
	c.token, c.username, c.password = resp.Token, username, password
}

func (c *client) changePassword() {
	c.expect(204, "POST", "/api/auth/password", map[string]string{"current": c.password, "new": "pw-" + c.username, "confirm": "pw-" + c.username}, nil)
	c.password = "pw-" + c.username
}

func (c *client) send(req *http.Request, want int, out any) []byte {
	c.t.Helper()
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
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
	fw.Write(file)
	if token != "" {
		mw.WriteField("token", token)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", c.base+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	c.send(req, want, out)
}
