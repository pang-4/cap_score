package config

import (
	"errors"
	"os"

	"github.com/joho/godotenv"
)

type Config struct {
	DatabaseURL   string
	AdminPassword string
	ListenAddr    string
	BackupDir     string
	FrontendDir   string
}

// Load는 환경 변수를 읽는다. .env 파일이 있으면 먼저 불러오되,
// 이미 설정된 환경 변수는 덮어쓰지 않는다.
func Load() (Config, error) {
	for _, path := range []string{".env", "../.env"} {
		_ = godotenv.Load(path) // 없는 파일은 건너뛴다
	}

	cfg := Config{
		DatabaseURL:   os.Getenv("DATABASE_URL"),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),
		ListenAddr:    os.Getenv("LISTEN_ADDR"),
		BackupDir:     os.Getenv("BACKUP_DIR"),
		FrontendDir:   os.Getenv("FRONTEND_DIR"),
	}
	if cfg.FrontendDir == "" {
		cfg.FrontendDir = "../frontend/dist"
	}
	if cfg.BackupDir == "" {
		cfg.BackupDir = "../backups"
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:8080" // 외부에서 직접 접속하지 못하게 로컬에서만 연다
	}
	if cfg.DatabaseURL == "" || cfg.AdminPassword == "" {
		return Config{}, errors.New("DATABASE_URL과 ADMIN_PASSWORD를 설정해야 합니다")
	}
	return cfg, nil
}
