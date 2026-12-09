package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/app"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/appdir"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// version 由发布构建注入，开发构建不自动更新。
var version = "dev"

// main 解析启动参数并建立本地应用运行环境。
func main() {
	dir := flag.String("data-dir", "", "覆盖本地数据目录")
	port := flag.Int("port", 0, "覆盖本机 HTTP 端口")
	showVersion := flag.Bool("version", false, "打印版本")
	_ = flag.Bool("headless", false, "不启动桌面窗口")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if *dir == "" {
		var err error
		*dir, err = appdir.Resolve()
		if err != nil {
			log.Fatal(err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *dir, *port); err != nil {
		log.Fatal(err)
	}
}

// run 初始化本地状态、启动 HTTP 服务并等待退出。
func run(ctx context.Context, dir string, port int) error {
	cfg, err := config.Open(dir)
	if err != nil {
		return err
	}
	if port != 0 {
		if err := cfg.Update(func(c *config.Config) error { c.MCP.Port = port; return nil }); err != nil {
			return err
		}
	}
	db, err := store.Open(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := gui.NewEvents()
	api := &gui.API{Config: cfg, Store: db, Events: events}
	host := app.NewHTTPHost(api.Handler())
	defer host.Close()
	api.Ops.ConfigChanged = func(_ context.Context, old, next config.Config) error {
		if old.MCP.Port != next.MCP.Port {
			_, err := host.Listen(next.MCP.Port)
			return err
		}
		return nil
	}
	api.Ops.Quit = func(_ context.Context, _, _ bool) error {
		cancel()
		return nil
	}
	url, err := host.Listen(cfg.Snapshot().MCP.Port)
	if err != nil {
		return err
	}
	fmt.Println("Kitchen Pass", version, url)
	<-ctx.Done()
	return nil
}
