package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"simsa/internal/ops"
)

const sessionTTL = 7 * time.Hour

type Role string

const (
	RoleAdmin   Role = "admin"
	RoleStudent Role = "student"
)

type Session struct {
	tokenHash          []byte
	Role               Role
	StudentID          int64  // 관리자면 0
	StudentNo          string // 관리자면 "admin"
	Name               string
	MustChangePassword bool
}

var errNoSession = errors.New("세션 없음")

func (s *Session) Actor() ops.Actor { return ops.Actor{Role: string(s.Role), ID: s.StudentNo} }

// 토큰 원문은 사용자에게만 주고, DB에는 해시만 저장한다 (DB가 유출돼도 세션을 쓸 수 없게).
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

type sessionStore struct {
	db *pgxpool.Pool
}

func (s *sessionStore) Create(ctx context.Context, acc account) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)

	var studentID *int64
	var adminID *int16
	if acc.role == RoleStudent {
		studentID = &acc.id
	} else {
		id := int16(acc.id)
		adminID = &id
	}

	_, err := s.db.Exec(ctx, `
		INSERT INTO sessions (token_hash, role, student_id, admin_id, expires_at)
		VALUES ($1, $2, $3, $4, $5)`,
		hashToken(token), acc.role, studentID, adminID, time.Now().Add(sessionTTL))
	return token, err
}

func (s *sessionStore) Lookup(ctx context.Context, token string) (*Session, error) {
	sess := &Session{tokenHash: hashToken(token)}
	var studentID *int64
	err := s.db.QueryRow(ctx, `
		SELECT s.role, s.student_id, COALESCE(st.student_no, 'admin'), COALESCE(st.name, '관리자'),
		       COALESCE(st.must_change_password, false)
		FROM sessions s
		LEFT JOIN students st ON st.id = s.student_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`,
		sess.tokenHash).Scan(&sess.Role, &studentID, &sess.StudentNo, &sess.Name, &sess.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoSession
	}
	if studentID != nil {
		sess.StudentID = *studentID
	}
	return sess, err
}

func (s *sessionStore) Delete(ctx context.Context, sess *Session) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, sess.tokenHash)
	return err
}

// DeleteOthers는 현재 세션만 남기고 같은 학생의 다른 세션을 모두 끊는다 (비밀번호 변경 후).
func (s *sessionStore) DeleteOthers(ctx context.Context, sess *Session) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE student_id = $1 AND token_hash <> $2`, sess.StudentID, sess.tokenHash)
	return err
}

func (s *sessionStore) DeleteExpired(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return err
}
