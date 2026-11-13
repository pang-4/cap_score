package auth

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"simsa/internal/httpx"
)

type ctxKey struct{}

func SessionFrom(ctx context.Context) *Session {
	sess, _ := ctx.Value(ctxKey{}).(*Session)
	return sess
}

// Require는 로그인한 사용자만 통과시킨다. roles를 주면 그 역할만 허용한다.
// 비밀번호를 아직 바꾸지 않은 학생은 막는다.
func (h *Handler) Require(next http.HandlerFunc, roles ...Role) http.HandlerFunc {
	return h.withSession(next, false, roles...)
}

func (h *Handler) withSession(next http.HandlerFunc, allowMustChange bool, roles ...Role) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			httpx.Error(w, http.StatusUnauthorized, "로그인이 필요합니다.")
			return
		}
		sess, err := h.sessions.Lookup(r.Context(), token)
		if errors.Is(err, errNoSession) {
			httpx.Error(w, http.StatusUnauthorized, "로그인이 만료되었습니다. 다시 로그인하세요.")
			return
		}
		if err != nil {
			httpx.Internal(w, err)
			return
		}
		if len(roles) > 0 && !slices.Contains(roles, sess.Role) {
			httpx.Error(w, http.StatusForbidden, "권한이 없습니다.")
			return
		}
		if sess.MustChangePassword && !allowMustChange {
			httpx.Error(w, http.StatusForbidden, "비밀번호를 먼저 변경하세요.")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, sess)))
	}
}
