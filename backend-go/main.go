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

// `flag` 是 Go 标准库用来解析**命令行参数**的包。

// ```go
// flag.Int / String / Bool ...      // 返回指针
// flag.IntVar / StringVar ...       // 传自己的变量地址，返回值填进去
// flag.Parse()                      // 解析 os.Args
// flag.Args()                       // 解析后的位置参数（非选项部分）
// flag.NArg()                       // 位置参数个数
// flag.PrintDefaults()              // 打印所有选项及默认值
// ```

func main() {
	port := flag.Int("port", 8000, "本机 HTTP 端口")
	dataDir := flag.String("data-dir", "", "聊天数据库和 records 所在目录")
	staticDir := flag.String("static-dir", "", "Vue 构建目录；留空时只开放 API")
	flag.Parse()
	if *port < 1 || *port > 65535 {
		log.Fatal("端口必须在 1 到 65535 之间")
	}
	// 文件/目录
	// os.Open / os.Create          // 打开、创建（返回 *os.File，需 Close）
	// os.ReadFile / WriteFile      // 一把读写整个文件，最常用，自动开关
	// os.Mkdir / MkdirAll          // 建目录，All 会连父目录一起建
	// os.Remove / RemoveAll        // 删文件 / 递归删目录
	// os.Rename                    // 改名、移动
	// os.Stat                      // 文件信息（大小、是不是目录、权限、修改时间）
	// os.ReadDir                   // 列目录
	// 环境变量
	// os.Getenv / os.Setenv / os.LookupEnv / os.Environ
	// 进程与参数
	// os.Args        // 命令行参数
	// os.Executable()// 自己可执行文件路径
	// os.Exit(code)  // 立即退出（defer 不执行）
	// os.Getpid()
	// os.StartProcess / os.Exec // 起子进程，实际多用于 exec.Command
	// 标准流与错误
	// os.Stdin / Stdout / Stderr
	// os.IsNotExist(err)     // 判断「文件不存在」，推荐 errors.Is(err, fs.ErrNotExist)
	// os.ErrPermission 等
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
	if err := applyPendingRestore(absoluteData, os.Getenv("AGENT_DESKTOP_DATA")); err != nil {
		log.Fatal("恢复备份失败，原数据未删除：", err)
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
