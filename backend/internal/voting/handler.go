// Package voting은 공개 목록(학부·학과·팀), 온라인 투표(학부·학과·학번·이름 + 학부별 1·2·3위), 관리자 투표 결과를 담당한다.
package voting

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/width"

	"simsa/internal/auth"
	"simsa/internal/export"
	"simsa/internal/httpx"
	"simsa/internal/ops"
)

const (
	ranksPerField = 3
	maxVoterText  = 50
)

type Handler struct {
	db  *pgxpool.Pool
	ops *ops.Runner
}

func NewHandler(db *pgxpool.Pool, runner *ops.Runner) *Handler {
	return &Handler{db: db, ops: runner}
}

func (h *Handler) Routes(mux *http.ServeMux, a *auth.Handler) {
	admin := func(fn http.HandlerFunc) http.HandlerFunc { return a.Require(fn, auth.RoleAdmin) }
	mux.HandleFunc("GET /api/options", h.options)
	mux.HandleFunc("POST /api/vote", h.vote)
	mux.HandleFunc("POST /api/vote/check", h.checkVote)
	mux.HandleFunc("GET /api/admin/voting/results", admin(h.results))
	mux.HandleFunc("GET /api/admin/voting/export/{format}", admin(export.Handler("votes", h.book)))
	mux.HandleFunc("GET /api/admin/voting/voters", admin(h.findVoters))
}

type option struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type teamOption struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	DepartmentID *int64 `json:"departmentId"` // 학과 저장 전에 올린 명단이면 null
}

type fieldOption struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Departments []option     `json:"departments"`
	Teams       []teamOption `json:"teams"` // 팀순서대로
}

// options는 로그인·투표 화면에 필요한 공개 목록(학부 → 학과, 학부별 팀)과 진행 상태를 한 번에 준다.
// 팀원 이름·학번은 넣지 않는다.
func (h *Handler) options(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, err := ops.ReadState(ctx, h.db)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	rows, err := h.db.Query(ctx, `
		SELECT f.id, f.name,
		       COALESCE((SELECT json_agg(json_build_object('id', d.id, 'name', d.name) ORDER BY d.sort_order)
		                 FROM departments d WHERE d.field_id = f.id), '[]'),
		       COALESCE((SELECT json_agg(json_build_object('id', t.id, 'name', t.name, 'departmentId', t.department_id) ORDER BY t.sort_order)
		                 FROM teams t WHERE t.field_id = f.id), '[]')
		FROM fields f ORDER BY f.sort_order`)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	fields, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fieldOption])
	httpx.Respond(w, map[string]any{"judging": st.Judging, "voting": st.Voting, "fields": fields}, err)
}

type fieldChoice struct {
	FieldID int64   `json:"fieldId"`
	TeamIDs []int64 `json:"teamIds"` // 1위, 2위, 3위 순서
}

const (
	voterStudent  = "student"
	voterStaff    = "staff"    // 교직원: 학부·학과 없이 부서·사번·이름
	voterIndustry = "industry" // 산업체: 학부·학과·학번 없이 업체명·성명
)

type voteRequest struct {
	VoterType    string        `json:"voterType"`    // 비우면 학생
	StudentNo    string        `json:"studentNo"`    // 학번·사번 (산업체는 비움)
	Organization string        `json:"organization"` // 산업체는 업체명, 교직원은 부서
	Name         string        `json:"name"`
	DepartmentID int64         `json:"departmentId"` // 학생만 (교직원·산업체는 0)
	Choices      []fieldChoice `json:"choices"`
}

// idKey는 학번·사번을 한 가지 표기로 맞춘다. 띄어쓰기·하이픈·대소문자·전각 문자를 바꿔 다시 투표하는 것을 막는다.
// 예: " 2026-1234 ", "２０２６１２３４" → "20261234", "s001" → "S001"
func idKey(no string) string {
	no = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return r
	}, width.Fold.String(httpx.CleanText(no)))
	return strings.ToUpper(no)
}

// tidy는 앞뒤 공백을 지우고, 안쪽 연속 공백은 한 칸으로, 전각 영문·숫자는 반각으로 바꾼다.
func tidy(s string) string {
	return strings.Join(strings.Fields(width.Fold.String(httpx.CleanText(s))), " ")
}

func (req *voteRequest) normalize() error {
	req.StudentNo, req.Organization, req.Name = idKey(req.StudentNo), tidy(req.Organization), tidy(req.Name)
	if req.VoterType == "" {
		req.VoterType = voterStudent
	}
	if err := req.checkIdentity(); err != nil {
		return err
	}
	if slices.ContainsFunc([]string{req.StudentNo, req.Organization, req.Name}, func(v string) bool {
		return utf8.RuneCountInString(v) > maxVoterText
	}) {
		return httpx.BadRequest("입력한 내용이 너무 깁니다.")
	}
	var fields []int64
	for _, c := range req.Choices {
		if slices.Contains(fields, c.FieldID) {
			return httpx.BadRequest("같은 학부가 두 번 들어 있습니다.")
		}
		fields = append(fields, c.FieldID)
		if len(c.TeamIDs) != ranksPerField || hasDuplicate(c.TeamIDs) {
			return httpx.BadRequest("학부마다 서로 다른 작품으로 1·2·3위를 모두 고르세요.")
		}
	}
	return nil
}

// checkIdentity는 소속별로 필요한 항목만 들어왔는지 확인한다.
func (req *voteRequest) checkIdentity() error {
	switch req.VoterType {
	case voterStudent:
		if req.DepartmentID <= 0 {
			return httpx.BadRequest("학과를 선택하세요.")
		}
	case voterStaff, voterIndustry:
		if req.DepartmentID != 0 {
			return httpx.BadRequest("교직원·산업체는 학과를 선택하지 않습니다.")
		}
	default:
		return httpx.BadRequest("소속을 다시 선택하세요.")
	}
	switch req.VoterType {
	case voterIndustry:
		if req.Organization == "" || req.Name == "" || req.StudentNo != "" {
			return httpx.BadRequest("업체명과 성명을 입력하세요.")
		}
	case voterStaff:
		if req.Organization == "" || req.StudentNo == "" || req.Name == "" {
			return httpx.BadRequest("부서, 사번, 이름을 입력하세요.")
		}
	default:
		if req.StudentNo == "" || req.Name == "" || req.Organization != "" {
			return httpx.BadRequest("학번과 이름을 입력하세요.")
		}
	}
	return nil
}

// insertVoter는 투표자를 저장한다. 학생은 고른 학과로 학부를 정하고, 교직원·산업체는 학부·학과 없이 저장한다.
func insertVoter(ctx context.Context, tx pgx.Tx, req voteRequest) (int64, error) {
	var id int64
	var err error
	switch req.VoterType {
	case voterStudent:
		err = tx.QueryRow(ctx, `
			INSERT INTO votes (voter_type, voter_student_no, voter_name, voter_field_id, department_id)
			SELECT 'student', $1, $2, field_id, id FROM departments WHERE id = $3
			RETURNING id`, req.StudentNo, req.Name, req.DepartmentID).Scan(&id)
	case voterStaff:
		err = tx.QueryRow(ctx, `
			INSERT INTO votes (voter_type, voter_student_no, voter_name, voter_org) VALUES ('staff', $1, $2, $3) RETURNING id`,
			req.StudentNo, req.Name, req.Organization).Scan(&id)
	case voterIndustry:
		err = tx.QueryRow(ctx, `
			INSERT INTO votes (voter_type, voter_org, voter_name) VALUES ('industry', $1, $2) RETURNING id`,
			req.Organization, req.Name).Scan(&id)
	}
	return id, err
}

func hasDuplicate(ids []int64) bool {
	sorted := slices.Clone(ids)
	slices.Sort(sorted)
	return len(slices.Compact(sorted)) != len(ids)
}

// flatten은 선택을 (학부, 순위, 팀) 세 배열로 펼친다. 한 번의 INSERT로 넣기 위함.
func (req *voteRequest) flatten() (fields, ranks []int16, teams []int64) {
	for _, c := range req.Choices {
		for i, team := range c.TeamIDs {
			fields = append(fields, int16(c.FieldID))
			ranks = append(ranks, int16(i+1))
			teams = append(teams, team)
		}
	}
	return fields, ranks, teams
}

func (h *Handler) vote(w http.ResponseWriter, r *http.Request) {
	var req voteRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	if err := req.normalize(); err != nil {
		httpx.Fail(w, err)
		return
	}

	ctx := r.Context()
	actor := ops.Actor{Role: "public", ID: req.StudentNo}
	err := h.ops.Tx(ctx, actor, "vote.submit", nil, func(tx pgx.Tx) error {
		st, err := ops.LockState(ctx, tx)
		if err != nil {
			return err
		}
		if st.Voting != ops.Open {
			return httpx.Conflict("지금은 투표 기간이 아닙니다.")
		}
		var fieldCount int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM fields`).Scan(&fieldCount); err != nil {
			return err
		}
		if len(req.Choices) != fieldCount {
			return httpx.BadRequest("모든 학부의 1·2·3위를 고르세요.")
		}

		voteID, err := insertVoter(ctx, tx, req)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return httpx.BadRequest("학과를 다시 선택하세요.")
		case ops.IsUniqueViolation(err, "votes_voter_student_no_key"):
			return httpx.Conflict("이미 투표한 학번 / 사번입니다.")
		case ops.IsUniqueViolation(err, "votes_industry_key"):
			return httpx.Conflict("이미 투표한 업체명·성명입니다.")
		case err != nil:
			return err
		}

		fields, ranks, teams := req.flatten()
		_, err = tx.Exec(ctx, `
			INSERT INTO vote_choices (vote_id, field_id, rank, team_id)
			SELECT $1, f, r, t FROM unnest($2::smallint[], $3::smallint[], $4::bigint[]) AS u(f, r, t)`,
			voteID, fields, ranks, teams)
		if ops.IsForeignKeyViolation(err) {
			return httpx.BadRequest("선택한 작품이 해당 학부의 작품이 아닙니다.")
		}
		return err
	})
	httpx.Done(w, err)
}

type TeamVotes struct {
	FieldID   int64  `json:"fieldId"`
	FieldName string `json:"fieldName"`
	TeamID    int64  `json:"teamId"`
	TeamName  string `json:"teamName"`
	Dept      string `json:"department"` // 학과 (학과 없이 올린 명단이면 빈 문자열)
	First     int64  `json:"first"`
	Second    int64  `json:"second"`
	Third     int64  `json:"third"`
	Total     int64  `json:"total"`
	Score     int64  `json:"score"` // 1위 3점 + 2위 2점 + 3위 1점
	Rank      int64  `json:"rank"`
	Tied      bool   `json:"tied"`
}

// 투표 순위 = 점수(1위 표 ×3 + 2위 표 ×2 + 3위 표 ×1) 높은 순. 점수가 같으면 공동 순위.
const resultsSQL = `
WITH counted AS (
	SELECT f.id AS field_id, f.name AS field_name, f.sort_order, t.id AS team_id, t.name AS team_name, t.sort_order AS team_order,
	       COALESCE(d.name, '') AS dept,
	       count(*) FILTER (WHERE vc.rank = 1) AS r1,
	       count(*) FILTER (WHERE vc.rank = 2) AS r2,
	       count(*) FILTER (WHERE vc.rank = 3) AS r3
	FROM teams t
	JOIN fields f ON f.id = t.field_id
	LEFT JOIN departments d ON d.id = t.department_id
	LEFT JOIN vote_choices vc ON vc.team_id = t.id
	GROUP BY f.id, t.id, d.name
), ranked AS (
	SELECT *, rank() OVER (PARTITION BY field_id ORDER BY 3*r1 + 2*r2 + r3 DESC) AS rnk FROM counted
)
SELECT field_id, field_name, team_id, team_name, dept, r1, r2, r3, r1 + r2 + r3, 3*r1 + 2*r2 + r3, rnk,
       count(*) OVER (PARTITION BY field_id, rnk) > 1
FROM ranked
ORDER BY sort_order, rnk, team_order`

func (h *Handler) load(ctx context.Context) (teams []TeamVotes, voters int64, err error) {
	if err = h.db.QueryRow(ctx, `SELECT count(*) FROM votes`).Scan(&voters); err != nil {
		return nil, 0, err
	}
	rows, err := h.db.Query(ctx, resultsSQL)
	if err != nil {
		return nil, 0, err
	}
	teams, err = pgx.CollectRows(rows, pgx.RowToStructByPos[TeamVotes])
	return teams, voters, err
}

func (h *Handler) results(w http.ResponseWriter, r *http.Request) {
	teams, voters, err := h.load(r.Context())
	httpx.Respond(w, map[string]any{"voters": voters, "teams": teams}, err)
}

// exportChoice는 내려받을 때 체크한 내용이다: ?part=results&part=voters&field=1&field=3
// field를 하나도 안 주면 모든 학부의 결과를 넣는다.
type exportChoice struct {
	results, voters bool
	fields          map[int64]bool
}

func parseExportChoice(r *http.Request) (exportChoice, error) {
	q := r.URL.Query()
	c := exportChoice{fields: map[int64]bool{}}
	for _, part := range q["part"] {
		switch part {
		case "results":
			c.results = true
		case "voters":
			c.voters = true
		default:
			return c, httpx.BadRequest("알 수 없는 내보내기 항목입니다.")
		}
	}
	for _, f := range q["field"] {
		id, err := strconv.ParseInt(f, 10, 64)
		if err != nil {
			return c, httpx.BadRequest("잘못된 학부입니다.")
		}
		c.fields[id] = true
	}
	if !c.results && !c.voters {
		return c, httpx.BadRequest("내보낼 내용을 하나 이상 고르세요.")
	}
	return c, nil
}

func (c exportChoice) includes(fieldID int64) bool { return len(c.fields) == 0 || c.fields[fieldID] }

func (h *Handler) book(r *http.Request) (*export.Book, error) {
	choice, err := parseExportChoice(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	b := export.NewBook("온라인 투표 결과")
	if choice.results {
		teams, _, err := h.load(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range teams {
			if !choice.includes(t.FieldID) {
				continue
			}
			rank := fmt.Sprint(t.Rank)
			if t.Tied {
				rank = "공동 " + rank
			}
			b.Sheet(t.FieldName, "학부", "학과", "팀", "순위", "점수", "1위 표", "2위 표", "3위 표", "표 합계").
				Add(t.FieldName, cmp.Or(t.Dept, "-"), t.TeamName, rank, t.Score, t.First, t.Second, t.Third, t.Total)
		}
	}
	if choice.voters {
		if err := h.addVoters(ctx, b); err != nil {
			return nil, err
		}
	}
	if b.Empty() {
		return nil, httpx.BadRequest("선택한 학부의 결과가 없습니다.")
	}
	return b, nil
}

// voterSQL은 투표자 한 명을 (학번·사번·업체명, 이름, 소속, 학과·부서, 투표 시각)으로 보여준다.
const voterSQL = `
		SELECT COALESCE(v.voter_student_no, v.voter_org), v.voter_name,
		       CASE v.voter_type WHEN 'staff' THEN '교직원' WHEN 'industry' THEN '산업체' ELSE f.name END,
		       COALESCE(d.name, CASE WHEN v.voter_type = 'staff' THEN v.voter_org END, '-'),
		       to_char(v.created_at AT TIME ZONE 'Asia/Seoul', 'YYYY-MM-DD HH24:MI:SS')
		FROM votes v
		LEFT JOIN departments d ON d.id = v.department_id
		LEFT JOIN fields f ON f.id = v.voter_field_id`

type voterView struct {
	ID    string `json:"id"` // 학번·사번, 산업체는 업체명
	Name  string `json:"name"`
	Group string `json:"group"` // 학부 / 교직원 / 산업체
	Dept  string `json:"dept"`  // 학과 / 부서
	At    string `json:"at"`
}

const maxVoterMatches = 30

// findVoters는 학번·사번(표기 차이 무시), 이름, 업체명 일부로 투표 기록을 찾는다 (최근 투표 순, 최대 30명).
func (h *Handler) findVoters(w http.ResponseWriter, r *http.Request) {
	q := tidy(r.URL.Query().Get("q"))
	if q == "" || utf8.RuneCountInString(q) > maxVoterText {
		httpx.Fail(w, httpx.BadRequest("찾을 학번·이름·업체명을 입력하세요."))
		return
	}
	text := strings.ToLower(strings.ReplaceAll(q, " ", ""))
	rows, err := h.db.Query(r.Context(), voterSQL+`
		WHERE strpos(v.voter_student_no, $1) > 0
		   OR strpos(lower(replace(v.voter_name, ' ', '')), $2) > 0
		   OR strpos(lower(replace(v.voter_org, ' ', '')), $2) > 0
		ORDER BY v.created_at DESC LIMIT $3`, idKey(q), text, maxVoterMatches)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[voterView])
	httpx.Respond(w, list, err)
}

// addVoters는 투표한 사람 명단(투표 순서대로)을 시트로 넣는다.
func (h *Handler) addVoters(ctx context.Context, b *export.Book) error {
	rows, err := h.db.Query(ctx, voterSQL+` ORDER BY v.created_at`)
	if err != nil {
		return err
	}
	voters := b.Sheet("투표자 명단", "학번 / 사번 / 업체명", "이름", "소속", "학과 / 부서", "투표 시각")
	var no, name, field, dept, at string
	_, err = pgx.ForEachRow(rows, []any{&no, &name, &field, &dept, &at}, func() error {
		voters.Add(no, name, field, dept, at)
		return nil
	})
	return err
}

type checkRequest struct {
	VoterType    string `json:"voterType"`    // student / staff / industry
	StudentNo    string `json:"studentNo"`    // 학번·사번
	Organization string `json:"organization"` // 산업체 업체명
	Name         string `json:"name"`
}

type checkResponse struct {
	Voted        bool   `json:"voted"`
	At           string `json:"at,omitempty"`           // 투표 시각 (본인 확인된 경우만)
	NameMismatch bool   `json:"nameMismatch,omitempty"` // 이 학번·사번으로 다른 성명의 투표가 있음
}

// nameMatchKey는 성명 비교용: 띄어쓰기·대소문자 무시.
func nameMatchKey(name string) string {
	return strings.ToLower(strings.ReplaceAll(tidy(name), " ", ""))
}

// checkVote는 본인이 투표했는지 알려 준다. 학번·사번(산업체는 업체명)과 성명이 모두 맞아야 투표 시각을 보여 주고,
// 번호는 맞는데 성명이 다르면 "다른 성명으로 투표됨"만 알려 준다 (누가 했는지는 보여 주지 않음).
func (h *Handler) checkVote(w http.ResponseWriter, r *http.Request) {
	var req checkRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	req.StudentNo, req.Organization, req.Name = idKey(req.StudentNo), tidy(req.Organization), tidy(req.Name)
	if slices.ContainsFunc([]string{req.StudentNo, req.Organization, req.Name}, func(v string) bool {
		return utf8.RuneCountInString(v) > maxVoterText
	}) {
		httpx.Fail(w, httpx.BadRequest("입력한 내용이 너무 깁니다."))
		return
	}

	ctx := r.Context()
	var name, at string
	var err error
	const atSQL = `to_char(created_at AT TIME ZONE 'Asia/Seoul', 'MM월 DD일 HH24:MI')`
	switch {
	case req.Name == "":
		err = httpx.BadRequest("성명을 입력하세요.")
	case req.VoterType == voterIndustry && req.Organization == "":
		err = httpx.BadRequest("업체명을 입력하세요.")
	case req.VoterType == voterIndustry:
		err = h.db.QueryRow(ctx, `SELECT voter_name, `+atSQL+` FROM votes
			WHERE voter_type = 'industry' AND lower(replace(voter_org, ' ', '')) = $1 AND lower(replace(voter_name, ' ', '')) = $2`,
			nameMatchKey(req.Organization), nameMatchKey(req.Name)).Scan(&name, &at)
	case req.StudentNo == "":
		err = httpx.BadRequest("학번 / 사번을 입력하세요.")
	default:
		err = h.db.QueryRow(ctx, `SELECT voter_name, `+atSQL+` FROM votes WHERE voter_student_no = $1`, req.StudentNo).Scan(&name, &at)
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		httpx.Respond(w, checkResponse{}, nil)
	case err != nil:
		httpx.Fail(w, err)
	case nameMatchKey(name) != nameMatchKey(req.Name):
		httpx.Respond(w, checkResponse{Voted: true, NameMismatch: true}, nil)
	default:
		httpx.Respond(w, checkResponse{Voted: true, At: at}, nil)
	}
}
