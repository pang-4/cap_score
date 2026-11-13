// Package auth는 로그인, 로그아웃, 비밀번호 변경과 접근 권한 검사를 담당한다.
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
)

const (
	AdminUsername = "admin"
	adminID       = 1
)

type Handler struct {
	db       *pgxpool.Pool
	hasher   *Hasher
	sessions *sessionStore
	limiter  *loginLimiter
}

func NewHandler(db *pgxpool.Pool, hasher *Hasher) *Handler {
	return &Handler{db: db, hasher: hasher, sessions: &sessionStore{db: db}, limiter: newLoginLimiter()}
}

func (h *Handler) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("POST /api/auth/logout", h.withSession(h.logout, true))
	mux.HandleFunc("GET /api/auth/me", h.withSession(h.me, true))
	mux.HandleFunc("POST /api/auth/password", h.withSession(h.changePassword, true, RoleStudent))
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

type account struct {
	role               Role
	id                 int64
	name               string
	passwordHash       string
	mustChangePassword bool
}

// findAccount는 아이디가 admin이면 관리자, 아니면 학번으로 학생을 찾는다.
// 계정이 없으면 found=false, err=nil을 돌려준다.
func (h *Handler) findAccount(ctx context.Context, username string) (acc account, found bool, err error) {
	if username == AdminUsername {
		acc = account{role: RoleAdmin, name: "관리자"}
		err = h.db.QueryRow(ctx, `SELECT id, password_hash FROM admins WHERE username = $1`, username).
			Scan(&acc.id, &acc.passwordHash)
	} else {
		acc = account{role: RoleStudent}
		err = h.db.QueryRow(ctx, `
			SELECT id, name, password_hash, must_change_password FROM students WHERE student_no = $1`, username).
			Scan(&acc.id, &acc.name, &acc.passwordHash, &acc.mustChangePassword)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return account{}, false, nil
	}
	return acc, err == nil, err
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type sessionResponse struct {
	Token              string `json:"token,omitempty"`
	Role               Role   `json:"role"`
	Name               string `json:"name"`
	MustChangePassword bool   `json:"mustChangePassword"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	username := strings.TrimSpace(req.Username)
	if h.limiter.Locked(username) {
		httpx.Error(w, http.StatusTooManyRequests, "로그인 실패가 반복되어 1분 동안 잠겼습니다. 잠시 후 다시 시도하세요.")
		return
	}

	acc, found, err := h.findAccount(r.Context(), username)
	if err != nil {
		httpx.Internal(w, err)
		return
	}
	ok, err := h.hasher.Verify(r.Context(), acc.passwordHash, req.Password)
	if err != nil {
		httpx.Internal(w, err)
		return
	}
	if !ok {
		if found {
			h.limiter.Fail(username)
		}
		httpx.Error(w, http.StatusUnauthorized, "아이디 또는 비밀번호가 올바르지 않습니다.")
		return
	}
	h.limiter.Reset(username)

	if err := h.sessions.DeleteExpired(r.Context()); err != nil {
		log.Printf("만료 세션 정리 실패: %v", err)
	}
	token, err := h.sessions.Create(r.Context(), acc)
	if err != nil {
		httpx.Internal(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sessionResponse{
		Token: token, Role: acc.role, Name: acc.name, MustChangePassword: acc.mustChangePassword,
	})
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.sessions.Delete(r.Context(), SessionFrom(r.Context())); err != nil {
		httpx.Internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	sess := SessionFrom(r.Context())
	httpx.WriteJSON(w, http.StatusOK, sessionResponse{
		Role: sess.Role, Name: sess.Name, MustChangePassword: sess.MustChangePassword,
	})
}

type passwordRequest struct {
	Current string `json:"current"`
	New     string `json:"new"`
	Confirm string `json:"confirm"`
}

func validateNewPassword(req passwordRequest) string {
	switch {
	case req.New == "":
		return "새 비밀번호를 입력하세요."
	case len(req.New) > maxPasswordLen:
		return "비밀번호가 너무 깁니다."
	case req.New == InitialPassword:
		return "초기 비밀번호(1111)는 사용할 수 없습니다."
	case req.New != req.Confirm:
		return "새 비밀번호와 확인 값이 다릅니다."
	}
	return ""
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordRequest
	if !httpx.ReadJSON(w, r, &req) {
		return
	}
	if msg := validateNewPassword(req); msg != "" {
		httpx.Error(w, http.StatusBadRequest, msg)
		return
	}

	ctx := r.Context()
	sess := SessionFrom(ctx)
	var currentHash string
	if err := h.db.QueryRow(ctx, `SELECT password_hash FROM students WHERE id = $1`, sess.StudentID).Scan(&currentHash); err != nil {
		httpx.Internal(w, err)
		return
	}
	ok, err := h.hasher.Verify(ctx, currentHash, req.Current)
	if err != nil {
		httpx.Internal(w, err)
		return
	}
	if !ok {
		httpx.Error(w, http.StatusBadRequest, "현재 비밀번호가 올바르지 않습니다.")
		return
	}

	newHash, err := h.hasher.Hash(ctx, req.New)
	if err != nil {
		httpx.Internal(w, err)
		return
	}
	if _, err := h.db.Exec(ctx, `
		UPDATE students SET password_hash = $1, must_change_password = false, updated_at = now()
		WHERE id = $2`, newHash, sess.StudentID); err != nil {
		httpx.Internal(w, err)
		return
	}
	if err := h.sessions.DeleteOthers(ctx, sess); err != nil {
		httpx.Internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
