package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"simsa/internal/admin"
	"simsa/internal/auth"
	"simsa/internal/config"
	"simsa/internal/httpx"
	"simsa/internal/judging"
	"simsa/internal/ops"
	"simsa/internal/results"
	"simsa/internal/roster"
	"simsa/internal/voting"
	"simsa/internal/web"
)

const maxDBConns = 20

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := openDB(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	handler, err := newHandler(ctx, db, cfg)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("서버 시작: http://%s", cfg.ListenAddr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// newHandler는 모든 API 경로를 묶는다 (서버와 통합 테스트가 같이 쓴다).
func newHandler(ctx context.Context, db *pgxpool.Pool, cfg config.Config) (http.Handler, error) {
	hasher := auth.NewHasher(runtime.NumCPU())
	if err := auth.EnsureAdmin(ctx, db, hasher, cfg.AdminPassword); err != nil {
		return nil, err
	}
	runner := ops.NewRunner(db, cfg.DatabaseURL, cfg.BackupDir)
	authH := auth.NewHandler(db, hasher)

	mux := http.NewServeMux()
	authH.Routes(mux)
	admin.NewHandler(db, runner).Routes(mux, authH)
	roster.NewHandler(db, runner, hasher).Routes(mux, authH)
	judging.NewHandler(db, runner).Routes(mux, authH)
	results.NewHandler(db).Routes(mux, authH)
	voting.NewHandler(db, runner).Routes(mux, authH)
	mux.Handle("/", fallback(cfg.FrontendDir))
	return httpx.Secure(mux), nil
}

// fallback은 위에 등록되지 않은 주소를 처리한다: 없는 API는 JSON 404, 그 밖의 GET은 화면 파일.
func fallback(frontendDir string) http.Handler {
	site := http.NotFoundHandler()
	if web.Available(frontendDir) {
		site = web.Handler(frontendDir)
	} else {
		log.Printf("화면 파일(%s)이 없어 API만 엽니다. 화면은 frontend에서 npm run build로 만듭니다.", frontendDir)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			httpx.Error(w, http.StatusNotFound, "없는 주소입니다.")
			return
		}
		site.ServeHTTP(w, r)
	})
}

// openDB는 연결을 미리 열어 두고 재사용하는 커넥션 풀을 만든다.
func openDB(ctx context.Context, url string) (*pgxpool.Pool, error) {
	poolCfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	poolCfg.MaxConns = maxDBConns
	db, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
