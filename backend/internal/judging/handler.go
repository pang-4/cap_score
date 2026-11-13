// Package judging은 학생의 점수 입력·제출과 관리자의 진행 현황·제출 해제·평가 초기화를 담당한다.
package judging

import (
	"context"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"simsa/internal/auth"
	"simsa/internal/httpx"
	"simsa/internal/ops"
)

type Handler struct {
	db  *pgxpool.Pool
	ops *ops.Runner
}

func NewHandler(db *pgxpool.Pool, runner *ops.Runner) *Handler {
	return &Handler{db: db, ops: runner}
}

func (h *Handler) Routes(mux *http.ServeMux, a *auth.Handler) {
	student := func(fn http.HandlerFunc) http.HandlerFunc { return a.Require(fn, auth.RoleStudent) }
	admin := func(fn http.HandlerFunc) http.HandlerFunc { return a.Require(fn, auth.RoleAdmin) }
	mux.HandleFunc("GET /api/judging", student(h.sheet))
	mux.HandleFunc("PUT /api/judging/evaluations/{teamId}", student(h.save))
	mux.HandleFunc("POST /api/judging/submit", student(h.submit))
	mux.HandleFunc("GET /api/admin/judging/progress", admin(h.progress))
	mux.HandleFunc("POST /api/admin/students/{id}/unsubmit", admin(h.unsubmit))
	mux.HandleFunc("POST /api/admin/judging/reset", admin(h.reset))
}

// Scores는 세 항목 점수. 빈칸은 null.
type Scores struct {
	Creativity  *int16 `json:"creativity"`
	Technical   *int16 `json:"technical"`
	Feasibility *int16 `json:"feasibility"`
}

var scoreRules = []struct {
	label    string
	min, max int16
}{{"창의성", 20, 40}, {"기술성", 20, 40}, {"실현가능성", 10, 20}}

func (s Scores) values() []*int16 { return []*int16{s.Creativity, s.Technical, s.Feasibility} }

// validate는 입력한 값만 범위를 검사한다 (빈칸 허용). 정수가 아닌 값은 JSON 해석 단계에서 거부된다.
func (s Scores) validate() error {
	for i, v := range s.values() {
		rule := scoreRules[i]
		if v != nil && (*v < rule.min || *v > rule.max) {
			return httpx.BadRequest(fmt.Sprintf("%s은(는) %d~%d점 사이로 입력하세요.", rule.label, rule.min, rule.max))
		}
	}
	return nil
}

func (s Scores) status() string {
	filled := 0
	for _, v := range s.values() {
		if v != nil {
			filled++
		}
	}
	switch filled {
	case 0:
		return "empty"
	case len(scoreRules):
		return "complete"
	}
	return "partial"
}

type target struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	ProjectTitle string `json:"projectTitle"`
	Scores
	Status string `json:"status"`
}

type sheetResponse struct {
	Judging   ops.Status `json:"judging"`
	Finalized bool       `json:"finalized"`
	Field     string     `json:"field"`
	Submitted bool       `json:"submitted"`
	Completed int        `json:"completed"`
	Teams     []target   `json:"teams"`
}

// sheet는 학생 본인의 평가표: 같은 분야에서 본인 팀을 뺀 팀들과 저장된 점수.
func (h *Handler) sheet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := auth.SessionFrom(ctx).StudentID
	var resp sheetResponse
	err := h.db.QueryRow(ctx, `
		SELECT f.name, s.submitted_at IS NOT NULL, st.judging_status, st.results_finalized
		FROM students s
		JOIN teams t ON t.id = s.team_id
		JOIN fields f ON f.id = t.field_id
		CROSS JOIN system_state st
		WHERE s.id = $1`, me).Scan(&resp.Field, &resp.Submitted, &resp.Judging, &resp.Finalized)
	if err != nil {
		httpx.Fail(w, err)
		return
	}

	rows, err := h.db.Query(ctx, `
		SELECT t.id, t.name, t.project_title, e.creativity, e.technical, e.feasibility
		FROM students s
		JOIN teams mine ON mine.id = s.team_id
		JOIN teams t ON t.field_id = mine.field_id AND t.id <> mine.id
		LEFT JOIN evaluations e ON e.team_id = t.id AND e.student_id = s.id
		WHERE s.id = $1
		ORDER BY t.id`, me)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	resp.Teams, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (target, error) {
		var t target
		err := row.Scan(&t.ID, &t.Name, &t.ProjectTitle, &t.Creativity, &t.Technical, &t.Feasibility)
		t.Status = t.Scores.status()
		return t, err
	})
	for _, t := range resp.Teams {
		if t.Status == "complete" {
			resp.Completed++
		}
	}
	httpx.Respond(w, resp, err)
}

// lockOwnSheet는 심사가 열려 있고 아직 제출 전인지 확인하며, 같은 학생의 저장·제출이 겹치지 않게 잠근다.
func lockOwnSheet(ctx context.Context, tx pgx.Tx, studentID int64) error {
	st, err := ops.LockState(ctx, tx)
	if err != nil {
		return err
	}
	if err := st.RequireJudgingOpen(); err != nil {
		return err
	}
	var submitted bool
	if err := tx.QueryRow(ctx, `SELECT submitted_at IS NOT NULL FROM students WHERE id = $1 FOR UPDATE`, studentID).
		Scan(&submitted); err != nil {
		return err
	}
	if submitted {
		return httpx.Conflict("이미 제출해서 수정할 수 없습니다.")
	}
	return nil
}

func (h *Handler) save(w http.ResponseWriter, r *http.Request) {
	teamID, err := httpx.PathID(r, "teamId")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	var scores Scores
	if !httpx.ReadJSON(w, r, &scores) {
		return
	}
	if err := scores.validate(); err != nil {
		httpx.Fail(w, err)
		return
	}

	ctx := r.Context()
	sess := auth.SessionFrom(ctx)
	detail := map[string]any{"teamId": teamID, "scores": scores}
	err = h.ops.Tx(ctx, sess.Actor(), "evaluation.save", detail, func(tx pgx.Tx) error {
		if err := lockOwnSheet(ctx, tx, sess.StudentID); err != nil {
			return err
		}
		var allowed bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM students s
				JOIN teams mine ON mine.id = s.team_id
				JOIN teams t ON t.field_id = mine.field_id AND t.id <> mine.id
				WHERE s.id = $1 AND t.id = $2)`, sess.StudentID, teamID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return httpx.Forbidden("평가할 수 없는 팀입니다.")
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO evaluations (student_id, team_id, creativity, technical, feasibility)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (student_id, team_id) DO UPDATE SET
				creativity = EXCLUDED.creativity, technical = EXCLUDED.technical,
				feasibility = EXCLUDED.feasibility, updated_at = now()`,
			sess.StudentID, teamID, scores.Creativity, scores.Technical, scores.Feasibility)
		return err
	})
	httpx.Done(w, err)
}

func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess := auth.SessionFrom(ctx)
	err := h.ops.Tx(ctx, sess.Actor(), "judging.submit", nil, func(tx pgx.Tx) error {
		if err := lockOwnSheet(ctx, tx, sess.StudentID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE students SET submitted_at = now() WHERE id = $1`, sess.StudentID)
		return err
	})
	httpx.Done(w, err)
}

type teamProgress struct {
	FieldID   int64  `json:"fieldId"`
	FieldName string `json:"fieldName"`
	TeamID    int64  `json:"teamId"`
	TeamName  string `json:"teamName"`
	Members   int    `json:"members"`
	Submitted int    `json:"submitted"`
}

// progress는 분야별·팀별로 몇 명이 제출했는지 보여준다 (예: 1 / 2).
func (h *Handler) progress(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `
		SELECT f.id, f.name, t.id, t.name, count(s.id)::int, count(s.submitted_at)::int
		FROM teams t
		JOIN fields f ON f.id = t.field_id
		LEFT JOIN students s ON s.team_id = t.id
		GROUP BY f.id, t.id
		ORDER BY f.sort_order, t.id`)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[teamProgress])
	httpx.Respond(w, list, err)
}

func (h *Handler) unsubmit(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := r.Context()
	err = h.ops.Tx(ctx, auth.SessionFrom(ctx).Actor(), "judging.unsubmit", map[string]any{"studentId": id},
		func(tx pgx.Tx) error {
			st, err := ops.LockState(ctx, tx)
			if err != nil {
				return err
			}
			if err := st.RequireJudgingOpen(); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE students SET submitted_at = NULL WHERE id = $1 AND submitted_at IS NOT NULL`, id)
			if err == nil && tag.RowsAffected() == 0 {
				return httpx.Conflict("제출하지 않은 학생입니다.")
			}
			return err
		})
	httpx.Done(w, err)
}

type resetRequest struct {
	StudentID *int64 `json:"studentId"` // 없으면 전체 초기화
}

// reset은 평가를 초기화한다 (한 학생 또는 전체). 두 번 확인은 화면에서, 백업은 여기서 한다.
func (h *Handler) reset(w http.ResponseWriter, r *http.Request) {
	var req resetRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	err := h.ops.BackupTx(ctx, auth.SessionFrom(ctx).Actor(), "evaluations.reset", req, func(tx pgx.Tx) error {
		st, err := ops.LockState(ctx, tx)
		if err != nil {
			return err
		}
		if err := st.RequireNotFinalized(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM evaluations WHERE $1::bigint IS NULL OR student_id = $1`, req.StudentID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE students SET submitted_at = NULL WHERE $1::bigint IS NULL OR id = $1`, req.StudentID)
		if err == nil && req.StudentID != nil && tag.RowsAffected() == 0 {
			return httpx.NotFound("없는 학생입니다.")
		}
		return err
	})
	httpx.Done(w, err)
}
