package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"hosts-configure/internal/api"
	"hosts-configure/internal/auth"
	"hosts-configure/internal/crypto"
	"hosts-configure/internal/remote"
	"hosts-configure/internal/scheduler"
	"hosts-configure/internal/store"
	"hosts-configure/web"
)

func main() {
	addr := flag.String("addr", ":58081", "HTTP server listen address")
	dataDir := flag.String("data", "./data", "Directory for SQLite DB and encryption key")
	flag.Parse()

	keyPath := filepath.Join(*dataDir, "master.key")
	dbPath := filepath.Join(*dataDir, "hosts-configure.db")
	authPath := filepath.Join(*dataDir, "admin.auth")

	cipher, err := crypto.NewCipher(keyPath)
	if err != nil {
		log.Fatalf("初始化加密密钥失败: %v", err)
	}

	authMgr := auth.NewManager(authPath)

	st, err := store.Open(dbPath, cipher)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()

	rem := remote.NewClient()
	sched := scheduler.NewRunner(st, rem)
	sched.Start()
	defer sched.Stop()

	staticFS, err := web.StaticFS()
	if err != nil {
		log.Fatalf("加载静态资源失败: %v", err)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           api.NewServer(st, rem, sched, authMgr, staticFS).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("hosts-configure 已启动，监听地址: http://%s (数据目录: %s)", *addr, *dataDir)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP 服务异常退出: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("正在关闭服务...")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
