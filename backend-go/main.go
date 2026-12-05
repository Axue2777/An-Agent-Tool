package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/joho/godotenv"
)

func main() {
	port := flag.Int("port", 8000, "本机 HTTP 端口")
	dataDir := flag.String("data-dir", "", "聊天数据库和 records 所在目录")
	staticDir := flag.String("static-dir", "", "Vue 构建目录；留空时只开放 API")
	flag.Parse()
	if *port < 1 || *port > 65535 {
		log.Fatal("端口必须在 1 到 65535 之间")
	}
	if *dataDir == "" {
		executable, _ := os.Executable()
		if filepath.Base(executable) == "agent-backend.exe" && os.Getenv("LOCALAPPDATA") != "" {
			// 安装版沿用旧后端的用户目录，聊天和附件无需重新导入。
			*dataDir = filepath.Join(os.Getenv("LOCALAPPDATA"), "AgentWorkspace")
		} else {
			*dataDir = filepath.Join(".", "backend-go-data")
		}
	}
	absoluteData, err := filepath.Abs(*dataDir)
	if err != nil {
		log.Fatal(err)
	}
	// 老项目的 .env 仅作未保存软件设置时的兼容来源，不写回或打印密钥。
	if err := godotenv.Overload(filepath.Join(absoluteData, ".env")); err != nil && !os.IsNotExist(err) {
		log.Print("旧 .env 文件无法读取，请在软件内重新保存 API 设置")
	}
	if *staticDir == "" {
		executable, _ := os.Executable()
		candidate := filepath.Join(filepath.Dir(executable), "..", "frontend")
		if _, err := os.Stat(filepath.Join(candidate, "index.html")); err == nil {
			*staticDir = candidate
		}
	}
	if err := os.MkdirAll(filepath.Join(absoluteData, "logs"), 0700); err != nil {
		log.Fatal(err)
	}
	logFile, err := os.OpenFile(filepath.Join(absoluteData, "logs", "backend.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		log.Fatal(err)
	}
	defer logFile.Close()
	log.SetOutput(io.MultiWriter(os.Stderr, logFile))
	store, err := openStore(filepath.Join(absoluteData, "agent.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer store.close()

	server := newServer(store, absoluteData, *staticDir)
	address := fmt.Sprintf("127.0.0.1:%d", *port)
	httpServer := &http.Server{
		Addr: address, Handler: server.routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stopped
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
	}()
	log.Printf("Go 后端监听 http://%s；数据目录：%s", address, absoluteData)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
