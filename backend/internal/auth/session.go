package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"simsa/internal/ops"
)

const sessionTTL = 7 * time.Hour

type Role string

const (
	RoleAdmin   Role = "admin"
	RoleStudent Role = "student" // 학생 심사단
)

type Session struct {
	tokenHash []byte
	Role      Role
	JudgeID   int64  // 관리자면 0
	StudentNo string // 관리자면 "admin"
	Name      string
	Team      string // 관리자면 ""
}

var errNoSession = errors.New("세션 없음")

func (s *Session) Actor() ops.Actor { return ops.Actor{Role: string(s.Role), ID: s.StudentNo} }

// 토큰 원문은 사용자에게만 주고, DB에는 해시만 저장한다 (DB가 유출돼도 세션을 쓸 수 없게).
func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type sessionStore struct {
	db *pgxpool.Pool
}

// Create는 새 세션을 만든다. judgeID와 adminID 중 하나만 준다.
// q로 트랜잭션을 넘기면 심사단 자리 확보와 세션 생성이 함께 성공하거나 함께 취소된다.
func (s *sessionStore) Create(ctx context.Context, q execer, role Role, judgeID *int64, adminID *int16) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	_, err := q.Exec(ctx, `
		INSERT INTO sessions (token_hash, role, judge_id, admin_id, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		hashToken(token), role, judgeID, adminID, time.Now().Add(sessionTTL))
	return token, err
}

func (s *sessionStore) Lookup(ctx context.Context, token string) (*Session, error) {
	sess := &Session{tokenHash: hashToken(token)}
	var judgeID *int64
	err := s.db.QueryRow(ctx, `
		SELECT s.role, s.judge_id, COALESCE(j.student_no, 'admin'), COALESCE(m.name, '관리자'), COALESCE(t.name, '')
		FROM sessions s
		LEFT JOIN judges j ON j.id = s.judge_id
		LEFT JOIN members m ON m.id = j.member_id
		LEFT JOIN teams t ON t.id = j.team_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`,
		sess.tokenHash).Scan(&sess.Role, &judgeID, &sess.StudentNo, &sess.Name, &sess.Team)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoSession
	}
	if judgeID != nil {
		sess.JudgeID = *judgeID
	}
	return sess, err
}

func (s *sessionStore) Delete(ctx context.Context, sess *Session) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, sess.tokenHash)
	return err
}

func (s *sessionStore) DeleteExpired(ctx context.Context) error {
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return err
}
