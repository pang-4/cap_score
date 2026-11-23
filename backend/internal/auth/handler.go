// Package auth는 로그인(관리자 비밀번호 / 학생 심사단 학부·팀·이름·학번), 로그아웃, 접근 권한 검사를 담당한다.
package auth

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"simsa/internal/httpx"
	"simsa/internal/ops"
)

const (
	AdminUsername = "admin"
	adminID       = 1
)

var (
	errTeamFull  = httpx.Conflict("이미 2명의 심사단이 심사를 하는 중입니다.")
	errOtherTeam = httpx.Conflict("이미 같은 학부의 다른 팀 소속으로 심사를 진행했습니다.")
	errNotMember = &httpx.Problem{Status: http.StatusUnauthorized, Msg: "명단에서 찾을 수 없습니다. 학부·팀·이름·학번을 다시 확인하세요."}
)

type Handler struct {
	db       *pgxpool.Pool
	ops      *ops.Runner
	hasher   *Hasher
	sessions *sessionStore
	limiter  *loginLimiter
}

func NewHandler(db *pgxpool.Pool, runner *ops.Runner, hasher *Hasher) *Handler {
	return &Handler{db: db, ops: runner, hasher: hasher, sessions: &sessionStore{db: db}, limiter: newLoginLimiter()}
}

func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", h.adminLogin)
	mux.HandleFunc("POST /api/auth/judge", h.judgeLogin)
	mux.HandleFunc("POST /api/auth/logout", h.Require(h.logout))
	mux.HandleFunc("GET /api/auth/me", h.Require(h.me))
}

// EnsureAdmin은 .env의 관리자 비밀번호가 DB에 해시로 들어 있도록 맞춘다.
func EnsureAdmin(ctx context.Context, db *pgxpool.Pool, hasher *Hasher, password string) error {
	var hash string
	err := db.QueryRow(ctx, `SELECT password_hash FROM admins WHERE id = $1`, adminID).Scan(&hash)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if ok, _ := hasher.Verify(ctx, hash, password); ok {
		return nil
	}
	newHash, err := hasher.Hash(ctx, password)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `
		INSERT INTO admins (id, username, password_hash) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET username = EXCLUDED.username, password_hash = EXCLUDED.password_hash`,
		adminID, AdminUsername, newHash)
	return err
}

type sessionResponse struct {
	Token string `json:"token,omitempty"`
	Role  Role   `json:"role"`
	Name  string `json:"name"`
	Team  string `json:"team,omitempty"`
}

type adminLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (h *Handler) adminLogin(w http.ResponseWriter, r *http.Request) {
	var req adminLoginRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if h.limiter.Locked(AdminUsername) {
		httpx.Error(w, http.StatusTooManyRequests, "로그인 실패가 반복되어 1분 동안 잠겼습니다. 잠시 후 다시 시도하세요.")
		return
	}

	// 아이디가 틀려도 같은 시간이 걸리도록 빈 해시로 비교한다.
	var hash string
	if strings.TrimSpace(req.Username) == AdminUsername {
		if err := h.db.QueryRow(ctx, `SELECT password_hash FROM admins WHERE id = $1`, adminID).Scan(&hash); err != nil {
			httpx.Fail(w, err)
			return
		}
	}
	ok, err := h.hasher.Verify(ctx, hash, req.Password)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	if !ok {
		h.limiter.Fail(AdminUsername)
		httpx.Error(w, http.StatusUnauthorized, "아이디 또는 비밀번호가 올바르지 않습니다.")
		return
	}
	h.limiter.Reset(AdminUsername)
	h.cleanExpired(ctx)

	id := int16(adminID)
	token, err := h.sessions.Create(ctx, h.db, RoleAdmin, nil, &id)
	httpx.Respond(w, sessionResponse{Token: token, Role: RoleAdmin, Name: "관리자"}, err)
}

type judgeLoginRequest struct {
	TeamID    int64  `json:"teamId"`
	StudentNo string `json:"studentNo"`
	Name      string `json:"name"`
}

// judgeLogin은 명단과 맞는 팀원을 그 팀의 심사단으로 로그인시킨다 (로그인하는 순간 심사단 자리 확보).
func (h *Handler) judgeLogin(w http.ResponseWriter, r *http.Request) {
	var req judgeLoginRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	req.StudentNo, req.Name = httpx.CleanID(req.StudentNo), httpx.CleanText(req.Name)
	if req.TeamID <= 0 || req.StudentNo == "" || req.Name == "" {
		httpx.Error(w, http.StatusBadRequest, "학부, 팀, 이름, 학번을 모두 입력하세요.")
		return
	}

	ctx := r.Context()
	h.cleanExpired(ctx)
	resp := sessionResponse{Role: RoleStudent, Name: req.Name}
	actor := ops.Actor{Role: string(RoleStudent), ID: req.StudentNo}
	err := h.ops.Tx(ctx, actor, "judge.login", map[string]any{"teamId": req.TeamID}, func(tx pgx.Tx) error {
		st, err := ops.LockState(ctx, tx)
		if err != nil {
			return err
		}
		var memberID int64
		var listed string
		err = tx.QueryRow(ctx, `
			SELECT m.id, m.name, t.name FROM members m JOIN teams t ON t.id = m.team_id
			WHERE m.team_id = $1 AND m.student_no = $2`,
			req.TeamID, req.StudentNo).Scan(&memberID, &listed, &resp.Team)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && nameKey(listed) != nameKey(req.Name)) {
			return errNotMember
		}
		if err != nil {
			return err
		}
		resp.Name = listed
		judgeID, err := claimSeat(ctx, tx, st, memberID, req.TeamID, req.StudentNo)
		if err != nil {
			return err
		}
		resp.Token, err = h.sessions.Create(ctx, tx, RoleStudent, &judgeID, nil)
		return err
	})
	httpx.Respond(w, resp, err)
}

// claimSeat은 이 사람의 심사단 자리를 돌려준다: 이미 이 팀 심사단이면 그 자리, 아니면 빈 자리(1번 → 2번)를 차지한다.
// 한 사람은 학부마다 한 팀에서만 심사단이 된다 (다른 학부 팀이면 따로 심사단 가능).
func claimSeat(ctx context.Context, tx pgx.Tx, st ops.State, memberID, teamID int64, studentNo string) (int64, error) {
	var judgeID, judgeTeam int64
	err := tx.QueryRow(ctx, `
		SELECT j.id, j.team_id FROM judges j
		WHERE j.student_no = $1 AND j.field_id = (SELECT field_id FROM teams WHERE id = $2)`,
		studentNo, teamID).Scan(&judgeID, &judgeTeam)
	switch {
	case err == nil && judgeTeam == teamID:
		return judgeID, nil // 같은 팀으로 다시 로그인
	case err == nil:
		return 0, errOtherTeam
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, err
	}
	if st.Finalized || st.Judging == ops.Closed {
		return 0, httpx.Conflict("심사가 종료되어 새로 심사단이 될 수 없습니다.")
	}

	// 같은 팀에 동시에 로그인하면 팀 행 잠금으로 한 명씩 차례로 처리한다.
	// 그래도 UNIQUE (team_id, slot)과 UNIQUE (student_no, field_id)가 마지막에 한 번 더 막는다.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM teams WHERE id = $1 FOR UPDATE`, teamID); err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO judges (member_id, team_id, field_id, student_no, slot)
		SELECT $1, $2, t.field_id, $3, s FROM teams t, generate_series(1, 2) AS s
		WHERE t.id = $2 AND s NOT IN (SELECT slot FROM judges WHERE team_id = $2)
		ORDER BY s LIMIT 1
		RETURNING id`, memberID, teamID, studentNo).Scan(&judgeID)
	switch {
	case errors.Is(err, pgx.ErrNoRows), ops.IsUniqueViolation(err, "judges_team_id_slot_key"):
		return 0, errTeamFull
	case ops.IsUniqueViolation(err, "judges_student_no_field_id_key"):
		return 0, errOtherTeam
	}
	return judgeID, err
}

// nameKey는 이름 비교용 키다. 학번이 사람을 가려 주므로 이름은 띄어쓰기·대소문자·괄호 속 표기를 무시한다.
// 예: 명단의 "홍길동(Hong Gildong)"은 "홍길동"으로도 로그인할 수 있다.
func nameKey(name string) string {
	if i := strings.IndexAny(name, "(（"); i >= 0 {
		name = name[:i]
	}
	return strings.ToLower(strings.Join(strings.Fields(name), ""))
}

func (h *Handler) cleanExpired(ctx context.Context) {
	if err := h.sessions.DeleteExpired(ctx); err != nil {
		log.Printf("만료 세션 정리 실패: %v", err)
	}
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	httpx.Done(w, h.sessions.Delete(r.Context(), SessionFrom(r.Context())))
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	sess := SessionFrom(r.Context())
	httpx.WriteJSON(w, http.StatusOK, sessionResponse{Role: sess.Role, Name: sess.Name, Team: sess.Team})
}
