// Package results는 심사 결과(팀별 평균·누적 총점·평가 인원·순위)를 계산하고 내려받게 한다.
package results

import (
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
}

type TeamResult struct {
	FieldID      int64    `json:"fieldId"`
	FieldName    string   `json:"fieldName"`
	TeamID       int64    `json:"teamId"`
	TeamName     string   `json:"teamName"`
	ProjectTitle string   `json:"projectTitle"`
	Average      *float64 `json:"average"` // 유효 평가가 없으면 null
	Total        int64    `json:"total"`
	Count        int64    `json:"count"`
	MaxCount     int64    `json:"maxCount"` // 같은 분야 다른 팀 학생 수 (보통 38)
	Rank         int64    `json:"rank"`
	Tied         bool     `json:"tied"` // 공동 순위
}

// 유효 평가 = 제출한 학생의 평가 중 세 항목이 모두 입력된 것(total이 있음).
// 순위 = 분야별 평균 → 누적 총점. 둘 다 같으면 같은 순위(공동).
const resultsSQL = `
WITH valid AS (
	SELECT e.team_id, e.total
	FROM evaluations e JOIN students s ON s.id = e.student_id
	WHERE s.submitted_at IS NOT NULL AND e.total IS NOT NULL
), scored AS (
	SELECT team_id, avg(total)::float8 AS average, sum(total) AS total, count(*) AS cnt
	FROM valid GROUP BY team_id
), members AS (
	SELECT t.id AS team_id, t.field_id, count(s.id) AS n
	FROM teams t LEFT JOIN students s ON s.team_id = t.id GROUP BY t.id
), ranked AS (
	SELECT f.id AS field_id, f.name AS field_name, f.sort_order, t.id AS team_id, t.name AS team_name, t.project_title,
	       sc.average, COALESCE(sc.total, 0) AS total, COALESCE(sc.cnt, 0) AS cnt,
	       sum(m.n) OVER (PARTITION BY f.id) - m.n AS max_cnt,
	       rank() OVER (PARTITION BY f.id ORDER BY sc.average DESC NULLS LAST, COALESCE(sc.total, 0) DESC) AS rnk
	FROM teams t
	JOIN fields f ON f.id = t.field_id
	JOIN members m ON m.team_id = t.id
	LEFT JOIN scored sc ON sc.team_id = t.id
)
SELECT field_id, field_name, team_id, team_name, project_title, average, total, cnt, max_cnt::bigint, rnk,
       count(*) OVER (PARTITION BY field_id, rnk) > 1
FROM ranked
ORDER BY sort_order, rnk, team_id`

func (h *Handler) load(ctx context.Context) ([]TeamResult, error) {
	rows, err := h.db.Query(ctx, resultsSQL)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TeamResult])
}

type summary struct {
	Name     string `json:"name"`
	Count    int64  `json:"count"`
	MaxCount int64  `json:"maxCount"`
}

// summarize는 분야별·전체 평가 인원 합계를 만든다 (예: 분야 760건 중, 전체 3,040건 중).
func summarize(teams []TeamResult) (fields []summary, total summary) {
	total.Name = "전체"
	index := map[int64]int{}
	for _, t := range teams {
		i, ok := index[t.FieldID]
		if !ok {
			i = len(fields)
			index[t.FieldID] = i
			fields = append(fields, summary{Name: t.FieldName})
		}
		fields[i].Count += t.Count
		fields[i].MaxCount += t.MaxCount
		total.Count += t.Count
		total.MaxCount += t.MaxCount
	}
	return fields, total
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	teams, err := h.load(r.Context())
	fields, total := summarize(teams)
	httpx.Respond(w, map[string]any{"teams": teams, "fields": fields, "total": total}, err)
}

func (h *Handler) book(r *http.Request) (*export.Book, error) {
	teams, err := h.load(r.Context())
	if err != nil {
		return nil, err
	}
	b := export.NewBook("심사 결과")
	sum := b.Sheet("요약", "분야", "유효 평가", "최대 평가")
	fields, total := summarize(teams)
	for _, f := range append(fields, total) {
		sum.Add(f.Name, f.Count, f.MaxCount)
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
		b.Sheet(t.FieldName, "순위", "팀", "작품 이름", "평균", "누적 총점", "평가 인원").
			Add(rank, t.TeamName, t.ProjectTitle, avg, t.Total, fmt.Sprintf("%d / %d", t.Count, t.MaxCount))
	}
	return b, nil
}
