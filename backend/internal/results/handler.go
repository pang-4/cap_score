// Package results는 심사 결과(팀별 평균·누적 총점·평가 인원·순위)를 계산하고 내려받게 한다.
package results

import (
	"cmp"
	"context"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"simsa/internal/auth"
	"simsa/internal/export"
	"simsa/internal/httpx"
)

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler { return &Handler{db: db} }

func (h *Handler) Routes(mux *http.ServeMux, a *auth.Handler) {
	mux.HandleFunc("GET /api/admin/results", a.Require(h.list, auth.RoleAdmin))
	mux.HandleFunc("GET /api/admin/results/export/{format}", a.Require(export.Handler("results", h.book), auth.RoleAdmin))
	mux.HandleFunc("GET /api/admin/results/judges/{format}", a.Require(export.Handler("judges", h.judgeBook), auth.RoleAdmin))
}

type TeamResult struct {
	FieldID   int64    `json:"fieldId"`
	FieldName string   `json:"fieldName"`
	TeamID    int64    `json:"teamId"`
	TeamName  string   `json:"teamName"`
	Dept      string   `json:"department"` // 학과 (학과 없이 올린 명단이면 빈 문자열)
	Average   *float64 `json:"average"`    // 유효 평가가 없으면 null
	Total     int64    `json:"total"`
	Count     int64    `json:"count"`
	MaxCount  int64    `json:"maxCount"` // 같은 분야 다른 팀의 심사단 자리 수
	Rank      int64    `json:"rank"`
	Tied      bool     `json:"tied"` // 공동 순위
}

// 심사단 자리 수 = 팀원 수와 2 중 작은 값 (팀원이 1명이면 1자리).
const seatsSQL = `SELECT t.id AS team_id, t.field_id, LEAST(count(m.id), 2) AS n
	FROM teams t LEFT JOIN members m ON m.team_id = t.id GROUP BY t.id`

// 유효 평가 = 제출한 심사단의 평가 중 세 항목이 모두 입력된 것(total이 있음).
// 순위 = 분야별 평균 → 누적 총점. 둘 다 같으면 같은 순위(공동).
const resultsSQL = `
WITH valid AS (
	SELECT e.team_id, e.total
	FROM evaluations e JOIN judges j ON j.id = e.judge_id
	WHERE j.submitted_at IS NOT NULL AND e.total IS NOT NULL
), scored AS (
	SELECT team_id, avg(total)::float8 AS average, sum(total) AS total, count(*) AS cnt
	FROM valid GROUP BY team_id
), seats AS (` + seatsSQL + `
), ranked AS (
	SELECT f.id AS field_id, f.name AS field_name, f.sort_order, t.id AS team_id, t.name AS team_name, t.sort_order AS team_order,
	       COALESCE(d.name, '') AS dept, sc.average, COALESCE(sc.total, 0) AS total, COALESCE(sc.cnt, 0) AS cnt,
	       sum(se.n) OVER (PARTITION BY f.id) - se.n AS max_cnt,
	       rank() OVER (PARTITION BY f.id ORDER BY sc.average DESC NULLS LAST, COALESCE(sc.total, 0) DESC) AS rnk
	FROM teams t
	JOIN fields f ON f.id = t.field_id
	JOIN seats se ON se.team_id = t.id
	LEFT JOIN departments d ON d.id = t.department_id
	LEFT JOIN scored sc ON sc.team_id = t.id
)
SELECT field_id, field_name, team_id, team_name, dept, average, total, cnt, max_cnt::bigint, rnk,
       count(*) OVER (PARTITION BY field_id, rnk) > 1
FROM ranked
ORDER BY sort_order, rnk, team_order`

func (h *Handler) load(ctx context.Context) ([]TeamResult, error) {
	rows, err := h.db.Query(ctx, resultsSQL)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TeamResult])
}

// Submission은 분야별 최종 제출 건수 (제출한 심사단 수 / 심사단 자리 수).
type Submission struct {
	Name      string `json:"name"`
	Submitted int64  `json:"submitted"`
	Seats     int64  `json:"seats"`
}

// submissions는 분야별 제출 건수와 맨 끝에 전체 합계를 돌려준다.
func (h *Handler) submissions(ctx context.Context) ([]Submission, error) {
	rows, err := h.db.Query(ctx, `
		WITH seats AS (`+seatsSQL+`)
		SELECT f.name,
		       (SELECT count(*) FROM judges j JOIN teams t ON t.id = j.team_id
		        WHERE t.field_id = f.id AND j.submitted_at IS NOT NULL),
		       COALESCE((SELECT sum(n) FROM seats WHERE seats.field_id = f.id), 0)::bigint
		FROM fields f ORDER BY f.sort_order`)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Submission])
	total := Submission{Name: "전체"}
	for _, f := range list {
		total.Submitted += f.Submitted
		total.Seats += f.Seats
	}
	return append(list, total), err
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	teams, err := h.load(r.Context())
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	subs, err := h.submissions(r.Context())
	httpx.Respond(w, map[string]any{"teams": teams, "submissions": subs}, err)
}

func (h *Handler) book(r *http.Request) (*export.Book, error) {
	teams, err := h.load(r.Context())
	if err != nil {
		return nil, err
	}
	subs, err := h.submissions(r.Context())
	if err != nil {
		return nil, err
	}
	b := export.NewBook("학생 심사 결과")
	sum := b.Sheet("제출 건수", "분야", "제출", "심사단 자리")
	for _, f := range subs {
		sum.Add(f.Name, f.Submitted, f.Seats)
	}
	for _, t := range teams {
		rank := fmt.Sprint(t.Rank)
		if t.Tied {
			rank = "공동 " + rank
		}
		avg := "-"
		if t.Average != nil {
			avg = fmt.Sprintf("%.2f", *t.Average)
		}
		b.Sheet(t.FieldName, "학부", "학과", "팀", "평균", "순위", "누적 총점", "평가 인원").
			Add(t.FieldName, cmp.Or(t.Dept, "-"), t.TeamName, avg, rank, t.Total, fmt.Sprintf("%d / %d", t.Count, t.MaxCount))
	}
	return b, nil
}

// judgeBook은 최종 제출한 학생 심사단 명단(제출 순서대로)을 온라인 투표의 투표자 명단과 같은 모양으로 만든다.
func (h *Handler) judgeBook(r *http.Request) (*export.Book, error) {
	rows, err := h.db.Query(r.Context(), `
		SELECT j.student_no, m.name, f.name, COALESCE(d.name, '-'), t.name,
		       to_char(j.submitted_at AT TIME ZONE 'Asia/Seoul', 'YYYY-MM-DD HH24:MI:SS')
		FROM judges j
		JOIN members m ON m.id = j.member_id
		JOIN teams t ON t.id = j.team_id
		JOIN fields f ON f.id = j.field_id
		LEFT JOIN departments d ON d.id = t.department_id
		WHERE j.submitted_at IS NOT NULL
		ORDER BY j.submitted_at, j.id`)
	if err != nil {
		return nil, err
	}
	b := export.NewBook("학생 심사단 명단")
	sheet := b.Sheet("심사단 명단", "학번", "이름", "소속", "학과", "팀", "제출 시각")
	var no, name, field, dept, team, at string
	_, err = pgx.ForEachRow(rows, []any{&no, &name, &field, &dept, &team, &at}, func() error {
		sheet.Add(no, name, field, dept, team, at)
		return nil
	})
	return b, err
}
