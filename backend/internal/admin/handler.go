// Package admin은 관리자가 버튼으로 바꾸는 운영 상태(심사·투표 시작/종료, 결과 확정/해제)를 담당한다.
package admin

import (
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
	admin := func(fn http.HandlerFunc) http.HandlerFunc { return a.Require(fn, auth.RoleAdmin) }
	mux.HandleFunc("GET /api/admin/state", admin(h.state))
	mux.HandleFunc("POST /api/admin/judging/open", admin(h.transition(ops.JudgingOpen, true)))
	mux.HandleFunc("POST /api/admin/judging/close", admin(h.transition(ops.JudgingClose, true)))
	mux.HandleFunc("POST /api/admin/voting/open", admin(h.transition(ops.VotingOpen, false)))
	mux.HandleFunc("POST /api/admin/voting/close", admin(h.transition(ops.VotingClose, false)))
	mux.HandleFunc("POST /api/admin/results/finalize", admin(h.transition(ops.ResultsFinalize, true)))
	mux.HandleFunc("POST /api/admin/results/unfinalize", admin(h.transition(ops.ResultsUnfinalize, true)))
}

func (h *Handler) state(w http.ResponseWriter, r *http.Request) {
	st, err := ops.ReadState(r.Context(), h.db)
	httpx.Respond(w, st, err)
}

// transition은 상태 변경 버튼 하나를 처리하고 바뀐 상태를 돌려준다. backup이면 바꾸기 전에 백업한다.
func (h *Handler) transition(t ops.Transition, backup bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		run := h.ops.Tx
		if backup {
			run = h.ops.BackupTx
		}
		err := run(ctx, auth.SessionFrom(ctx).Actor(), t.Action, nil, func(tx pgx.Tx) error { return t.Apply(ctx, tx) })
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		h.state(w, r)
	}
}
