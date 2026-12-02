// cmd/claw/serve.go
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cszmzh/qw-claw/internal/app"
	"github.com/cszmzh/qw-claw/internal/approval"
	"github.com/cszmzh/qw-claw/internal/engine"
)

// runServe 启动飞书 / 企业微信机器人常驻服务
func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "用法: claw serve\n\n启动飞书 / 企业微信机器人服务，开关由 FEISHU_ENABLED / WECOM_ENABLED 控制")
	}
	_ = fs.Parse(args)

	app.LoadEnv()

	cwd, _ := os.Getwd()
	mode, ok := engine.ParseMode(os.Getenv("AGENT_MODE"))
	if !ok {
		mode = engine.ModeFast.Info()
	}
	app.Serve(app.ServeConfig{
		Name:        "雪茄",
		WorkDir:     filepath.Join(cwd, "workspace"),
		Policy:      approval.DefaultPolicy(),
		DefaultMode: mode.Mode,
	})
}
