// Package ops는 모든 데이터 변경이 거치는 공통 경로다:
// 트랜잭션, 감사 로그, 변경 전 백업, 운영 상태 검사.
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Actor는 감사 로그에 남길 "누가".
type Actor struct {
	Role string
	ID   string
}

type Runner struct {
	db        *pgxpool.Pool
	dbURL     string
	backupDir string
}

func NewRunner(db *pgxpool.Pool, dbURL, backupDir string) *Runner {
	return &Runner{db: db, dbURL: dbURL, backupDir: backupDir}
}

// Tx는 fn과 감사 로그 기록을 한 트랜잭션으로 실행한다. 하나라도 실패하면 모두 취소된다.
func (r *Runner) Tx(ctx context.Context, actor Actor, action string, detail any, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		return writeAudit(ctx, tx, actor, action, detail)
	})
}

// BackupTx는 DB 전체를 백업한 뒤 Tx를 실행한다. 백업이 실패하면 변경하지 않는다.
func (r *Runner) BackupTx(ctx context.Context, actor Actor, action string, detail any, fn func(pgx.Tx) error) error {
	if err := r.backup(ctx, action); err != nil {
		return err
	}
	return r.Tx(ctx, actor, action, detail, fn)
}

func writeAudit(ctx context.Context, tx pgx.Tx, actor Actor, action string, detail any) error {
	if detail == nil {
		detail = struct{}{}
	}
	payload, err := json.Marshal(detail)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (actor_role, actor_id, action, detail) VALUES ($1, $2, $3, $4)`,
		actor.Role, actor.ID, action, payload)
	return err
}

// backup은 pg_dump로 백업 파일을 만든다. 인자는 셸을 거치지 않고 그대로 전달된다.
func (r *Runner) backup(ctx context.Context, reason string) error {
	if err := os.MkdirAll(r.backupDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(r.backupDir, time.Now().Format("20060102-150405.000")+"_"+reason+".dump")
	cmd := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--file="+path, "--dbname="+r.dbURL)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("백업 실패: %w: %s", err, out)
	}
	_, err := r.db.Exec(ctx, `INSERT INTO backups (reason, file_path) VALUES ($1, $2)`, reason, path)
	return err
}

// IsUniqueViolation은 err가 지정한 UNIQUE 제약 위반인지 확인한다.
func IsUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == constraint
}

func IsForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}
