package main

import (
	"flag"
	"log"
	"net/http"
	"os"
)

func main() {
	cfg := loadConfig()
	jwtSecret = cfg.SecretKey
	addr := flag.String("addr", "", "监听地址，例如 :8897")
	flag.Parse()
	if *addr == "" {
		*addr = ":" + env("EYA_PORT", "8897")
	}
	if err := initDB(cfg); err != nil {
		log.Fatalf("数据库初始化失败: %v", err)
	}
	defer db.Close()
	// 清理上次进程遗留的在线记录
	execUpdate("DELETE FROM online")
	loadFernetKey(cfg)

	app := newApp(cfg)
	log.Printf("统一网关（Go）已启动: http://0.0.0.0%s  数据目录 %s", *addr, cfg.DataDir)
	if err := http.ListenAndServe(*addr, app.withMiddleware(app)); err != nil {
		log.Printf("服务退出: %v", err)
		os.Exit(1)
	}
}
