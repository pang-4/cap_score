// Package voting은 온라인 투표(학부·학과·학번·이름 + 학부별 1·2·3위)와 관리자 투표 결과를 담당한다.
package voting

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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
	mux.HandleFunc("GET /api/vote/options", h.options)
	mux.HandleFunc("POST /api/vote", h.vote)
	mux.HandleFunc("GET /api/admin/voting/results", admin(h.results))
	mux.HandleFunc("GET /api/admin/voting/export/{format}", admin(export.Handler("votes", h.book)))
}

type option struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type teamOption struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	ProjectTitle string `json:"projectTitle"`
}

type fieldOption struct {
	ID          int64        `json:"id"`
	Name        string       `json:"name"`
	Departments []option     `json:"departments"`
	Teams       []teamOption `json:"teams"`
}

// options는 투표 화면에 필요한 목록(학부 → 학과, 학부별 작품)을 한 번에 준다.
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
		       COALESCE((SELECT json_agg(json_build_object('id', t.id, 'name', t.name, 'projectTitle', t.project_title) ORDER BY t.id)
		                 FROM teams t WHERE t.field_id = f.id), '[]')
		FROM fields f ORDER BY f.sort_order`)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	fields, err := pgx.CollectRows(rows, pgx.RowToStructByPos[fieldOption])
	httpx.Respond(w, map[string]any{"voting": st.Voting, "fields": fields}, err)
}

type fieldChoice struct {
	FieldID int64   `json:"fieldId"`
	TeamIDs []int64 `json:"teamIds"` // 1위, 2위, 3위 순서
}

type voteRequest struct {
	StudentNo    string        `json:"studentNo"`
	Name         string        `json:"name"`
	DepartmentID int64         `json:"departmentId"`
	Choices      []fieldChoice `json:"choices"`
}

func (req *voteRequest) normalize() error {
	req.StudentNo, req.Name = strings.TrimSpace(req.StudentNo), strings.TrimSpace(req.Name)
	if req.StudentNo == "" || req.Name == "" || req.DepartmentID <= 0 {
		return httpx.BadRequest("학과, 학번, 이름을 모두 입력하세요.")
	}
	if utf8.RuneCountInString(req.StudentNo) > maxVoterText || utf8.RuneCountInString(req.Name) > maxVoterText {
		return httpx.BadRequest("학번 또는 이름이 너무 깁니다.")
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

		var voteID int64
		err = tx.QueryRow(ctx, `
			INSERT INTO votes (voter_student_no, voter_name, voter_field_id, department_id)
			SELECT $1, $2, field_id, id FROM departments WHERE id = $3
			RETURNING id`, req.StudentNo, req.Name, req.DepartmentID).Scan(&voteID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return httpx.BadRequest("학과를 다시 선택하세요.")
		case ops.IsUniqueViolation(err, "votes_voter_student_no_key"):
			return httpx.Conflict("이미 투표한 학번입니다.")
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
	FieldID      int64  `json:"fieldId"`
	FieldName    string `json:"fieldName"`
	TeamID       int64  `json:"teamId"`
	TeamName     string `json:"teamName"`
	ProjectTitle string `json:"projectTitle"`
	First        int64  `json:"first"`
	Second       int64  `json:"second"`
	Third        int64  `json:"third"`
	Total        int64  `json:"total"`
	Rank         int64  `json:"rank"`
	Tied         bool   `json:"tied"`
}

// 투표 순위 = 1위 표 → 2위 표 → 3위 표 수. 모두 같으면 공동 순위.
const resultsSQL = `
WITH counted AS (
	SELECT f.id AS field_id, f.name AS field_name, f.sort_order, t.id AS team_id, t.name AS team_name, t.project_title,
	       count(*) FILTER (WHERE vc.rank = 1) AS r1,
	       count(*) FILTER (WHERE vc.rank = 2) AS r2,
	       count(*) FILTER (WHERE vc.rank = 3) AS r3
	FROM teams t
	JOIN fields f ON f.id = t.field_id
	LEFT JOIN vote_choices vc ON vc.team_id = t.id
	GROUP BY f.id, t.id
), ranked AS (
	SELECT *, rank() OVER (PARTITION BY field_id ORDER BY r1 DESC, r2 DESC, r3 DESC) AS rnk FROM counted
)
SELECT field_id, field_name, team_id, team_name, project_title, r1, r2, r3, r1 + r2 + r3, rnk,
       count(*) OVER (PARTITION BY field_id, rnk) > 1
FROM ranked
ORDER BY sort_order, rnk, team_id`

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

func (h *Handler) book(r *http.Request) (*export.Book, error) {
	ctx := r.Context()
	teams, _, err := h.load(ctx)
	if err != nil {
		return nil, err
	}
	b := export.NewBook("온라인 투표 결과")
	for _, t := range teams {
		rank := fmt.Sprint(t.Rank)
		if t.Tied {
			rank = "공동 " + rank
		}
		b.Sheet(t.FieldName, "순위", "팀", "작품 이름", "1위 표", "2위 표", "3위 표", "합계").
			Add(rank, t.TeamName, t.ProjectTitle, t.First, t.Second, t.Third, t.Total)
	}

	rows, err := h.db.Query(ctx, `
		SELECT v.voter_student_no, v.voter_name, f.name, d.name, to_char(v.created_at AT TIME ZONE 'Asia/Seoul', 'YYYY-MM-DD HH24:MI:SS')
		FROM votes v JOIN departments d ON d.id = v.department_id JOIN fields f ON f.id = v.voter_field_id
		ORDER BY v.created_at`)
	if err != nil {
		return nil, err
	}
	voters := b.Sheet("투표자", "학번", "이름", "학부", "학과", "투표 시각")
	var no, name, field, dept, at string
	_, err = pgx.ForEachRow(rows, []any{&no, &name, &field, &dept, &at}, func() error {
		voters.Add(no, name, field, dept, at)
		return nil
	})
	return b, err
}
