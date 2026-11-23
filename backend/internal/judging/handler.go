// Package judging은 심사단의 점수 입력·제출과 관리자의 진행 현황·제출 해제·심사단 해제·평가 초기화를 담당한다.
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
	mux.HandleFunc("POST /api/admin/judges/{id}/unsubmit", admin(h.unsubmit))
	mux.HandleFunc("POST /api/admin/judges/{id}/release", admin(h.release))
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
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Scores
	Status string `json:"status"`
}

type sheetResponse struct {
	Judging   ops.Status `json:"judging"`
	Finalized bool       `json:"finalized"`
	Field     string     `json:"field"`
	Team      string     `json:"team"`
	Submitted bool       `json:"submitted"`
	Completed int        `json:"completed"`
	Teams     []target   `json:"teams"`
}

// ownTeam은 팀 t가 심사단 j 본인이 속한 팀인지 (같은 학번이 여러 팀에 있으면 그 팀 모두).
const ownTeam = `EXISTS (SELECT 1 FROM members m WHERE m.team_id = t.id AND m.student_no = j.student_no)`

// sheet는 심사단 본인의 평가표: 같은 분야에서 본인이 속한 팀을 모두 뺀 팀들(팀순서대로)과 저장된 점수.
func (h *Handler) sheet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	me := auth.SessionFrom(ctx).JudgeID
	var resp sheetResponse
	err := h.db.QueryRow(ctx, `
		SELECT f.name, t.name, j.submitted_at IS NOT NULL, st.judging_status, st.results_finalized
		FROM judges j
		JOIN teams t ON t.id = j.team_id
		JOIN fields f ON f.id = t.field_id
		CROSS JOIN system_state st
		WHERE j.id = $1`, me).Scan(&resp.Field, &resp.Team, &resp.Submitted, &resp.Judging, &resp.Finalized)
	if err != nil {
		httpx.Fail(w, err)
		return
	}

	rows, err := h.db.Query(ctx, `
		SELECT t.id, t.name, e.creativity, e.technical, e.feasibility
		FROM judges j
		JOIN teams mine ON mine.id = j.team_id
		JOIN teams t ON t.field_id = mine.field_id AND NOT `+ownTeam+`
		LEFT JOIN evaluations e ON e.team_id = t.id AND e.judge_id = j.id
		WHERE j.id = $1
		ORDER BY t.sort_order`, me)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	resp.Teams, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (target, error) {
		var t target
		err := row.Scan(&t.ID, &t.Name, &t.Creativity, &t.Technical, &t.Feasibility)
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

// lockOwnSheet는 심사가 열려 있고 아직 제출 전인지 확인하며, 같은 심사단의 저장·제출이 겹치지 않게 잠근다.
func lockOwnSheet(ctx context.Context, tx pgx.Tx, judgeID int64) error {
	st, err := ops.LockState(ctx, tx)
	if err != nil {
		return err
	}
	if err := st.RequireJudgingOpen(); err != nil {
		return err
	}
	var submitted bool
	if err := tx.QueryRow(ctx, `SELECT submitted_at IS NOT NULL FROM judges WHERE id = $1 FOR UPDATE`, judgeID).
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
		if err := lockOwnSheet(ctx, tx, sess.JudgeID); err != nil {
			return err
		}
		var allowed bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM judges j
				JOIN teams mine ON mine.id = j.team_id
				JOIN teams t ON t.field_id = mine.field_id AND NOT `+ownTeam+`
				WHERE j.id = $1 AND t.id = $2)`, sess.JudgeID, teamID).Scan(&allowed); err != nil {
			return err
		}
		if !allowed {
			return httpx.Forbidden("평가할 수 없는 팀입니다.")
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO evaluations (judge_id, team_id, creativity, technical, feasibility)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (judge_id, team_id) DO UPDATE SET
				creativity = EXCLUDED.creativity, technical = EXCLUDED.technical,
				feasibility = EXCLUDED.feasibility, updated_at = now()`,
			sess.JudgeID, teamID, scores.Creativity, scores.Technical, scores.Feasibility)
		return err
	})
	httpx.Done(w, err)
}

func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sess := auth.SessionFrom(ctx)
	err := h.ops.Tx(ctx, sess.Actor(), "judging.submit", nil, func(tx pgx.Tx) error {
		if err := lockOwnSheet(ctx, tx, sess.JudgeID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE judges SET submitted_at = now() WHERE id = $1`, sess.JudgeID)
		return err
	})
	httpx.Done(w, err)
}

type teamProgress struct {
	FieldID   int64  `json:"fieldId"`
	FieldName string `json:"fieldName"`
	TeamID    int64  `json:"teamId"`
	TeamName  string `json:"teamName"`
	Seats     int    `json:"seats"`     // 심사단 최대 인원 (팀원이 1명이면 1)
	Judges    int    `json:"judges"`    // 로그인해서 심사단이 된 인원
	Submitted int    `json:"submitted"` // 그중 최종 제출한 인원
}

// progress는 분야별·팀별로 심사단 몇 명이 로그인·제출했는지 보여준다 (예: 심사단 2/2 · 제출 1).
func (h *Handler) progress(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `
		SELECT f.id, f.name, t.id, t.name,
		       LEAST((SELECT count(*) FROM members m WHERE m.team_id = t.id), 2)::int,
		       count(j.id)::int, count(j.submitted_at)::int
		FROM teams t
		JOIN fields f ON f.id = t.field_id
		LEFT JOIN judges j ON j.team_id = t.id
		GROUP BY f.id, t.id
		ORDER BY f.sort_order, t.sort_order`)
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
	err = h.ops.Tx(ctx, auth.SessionFrom(ctx).Actor(), "judging.unsubmit", map[string]any{"judgeId": id},
		func(tx pgx.Tx) error {
			st, err := ops.LockState(ctx, tx)
			if err != nil {
				return err
			}
			if err := st.RequireJudgingOpen(); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE judges SET submitted_at = NULL WHERE id = $1 AND submitted_at IS NOT NULL`, id)
			if err == nil && tag.RowsAffected() == 0 {
				return httpx.Conflict("제출하지 않은 심사단입니다.")
			}
			return err
		})
	httpx.Done(w, err)
}

// release는 잘못 로그인한 심사단을 풀어준다: 자리와 그 사람이 입력한 점수를 지워, 다른 팀원이 로그인할 수 있게 한다.
func (h *Handler) release(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := r.Context()
	err = h.ops.BackupTx(ctx, auth.SessionFrom(ctx).Actor(), "judge.release", map[string]any{"judgeId": id},
		func(tx pgx.Tx) error {
			st, err := ops.LockState(ctx, tx)
			if err != nil {
				return err
			}
			if err := st.RequireNotFinalized(); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `DELETE FROM judges WHERE id = $1`, id) // 점수·로그인 세션도 함께 삭제 (CASCADE)
			if err == nil && tag.RowsAffected() == 0 {
				return httpx.NotFound("이미 해제된 심사단입니다.")
			}
			return err
		})
	httpx.Done(w, err)
}

type resetRequest struct {
	JudgeID *int64 `json:"judgeId"` // 없으면 전체 초기화
}

// reset은 평가를 초기화한다 (심사단 한 명 또는 전체). 심사단 자리는 그대로 둔다. 두 번 확인은 화면에서, 백업은 여기서 한다.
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
		if _, err := tx.Exec(ctx, `DELETE FROM evaluations WHERE $1::bigint IS NULL OR judge_id = $1`, req.JudgeID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE judges SET submitted_at = NULL WHERE $1::bigint IS NULL OR id = $1`, req.JudgeID)
		if err == nil && req.JudgeID != nil && tag.RowsAffected() == 0 {
			return httpx.NotFound("없는 심사단입니다.")
		}
		return err
	})
	httpx.Done(w, err)
}
