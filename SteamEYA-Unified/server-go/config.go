package main

import (
	"os"
	"path/filepath"
	"runtime"
)

// Config 对应 Python 端 config.py 的环境变量约定。
type Config struct {
	BaseDir      string
	DataDir      string
	DBPath       string
	KeyPath      string
	UploadDir    string
	WebDir       string
	SecretKey    string
	AdminUser    string
	AdminPass    string
	InviteNeeded bool
	InstallID    string
	LANMode      bool
	AllowLocal   bool
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// findBaseDir 返回 server-go 的上一级（即 server/）目录。
func findBaseDir() string {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		for i := 0; i < 4; i++ {
			if dirExists(filepath.Join(dir, "web")) {
				return dir
			}
			dir = filepath.Dir(dir)
		}
	}
	if wd, err := os.Getwd(); err == nil {
		for i := 0; i < 4; i++ {
			if dirExists(filepath.Join(wd, "web")) {
				return wd
			}
			if dirExists(filepath.Join(wd, "..", "web")) {
				return filepath.Clean(filepath.Join(wd, ".."))
			}
			wd = filepath.Dir(wd)
		}
	}
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(file))
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func loadConfig() *Config {
	base := findBaseDir()
	dataDir := env("EYA_DATA_DIR", filepath.Join(base, "server", "data"))
	if _, err := os.Stat(filepath.Join(base, "server")); err != nil {
		dataDir = env("EYA_DATA_DIR", filepath.Join(base, "data"))
	}
	webDir := env("EYA_WEB_DIR", filepath.Join(base, "web"))
	uploadDir := filepath.Join(dataDir, "uploads")
	for _, d := range []string{
		dataDir, uploadDir,
		filepath.Join(uploadDir, "avatars"), filepath.Join(uploadDir, "stickers"),
		filepath.Join(uploadDir, "releases"), filepath.Join(uploadDir, "points"),
		filepath.Join(uploadDir, "orders"), filepath.Join(uploadDir, "gacha"),
		filepath.Join(uploadDir, "groupfiles"), filepath.Join(uploadDir, "group-uploads"),
		filepath.Join(uploadDir, "images"), filepath.Join(uploadDir, "videos"),
		filepath.Join(uploadDir, "files"), filepath.Join(uploadDir, "backgrounds"),
		filepath.Join(uploadDir, "eat"),
	} {
		_ = os.MkdirAll(d, 0o755)
	}
	return &Config{
		BaseDir:      base,
		DataDir:      dataDir,
		DBPath:       env("EYA_DB_PATH", filepath.Join(dataDir, "unified.db")),
		KeyPath:      filepath.Join(dataDir, "master.key"),
		UploadDir:    uploadDir,
		WebDir:       webDir,
		SecretKey:    env("EYA_SECRET_KEY", "change-me-unified-2026"),
		AdminUser:    env("EYA_ADMIN_USERNAME", "admin"),
		AdminPass:    env("EYA_ADMIN_PASSWORD", "admin123"),
		InviteNeeded: env("EYA_INVITE_REQUIRED", "1") == "1",
		InstallID:    os.Getenv("EYA_INSTALL_ID"),
		LANMode:      os.Getenv("EYA_LAN_MODE") == "1",
		AllowLocal:   os.Getenv("EYA_ALLOW_LOCAL_AUTH") == "1",
	}
}
