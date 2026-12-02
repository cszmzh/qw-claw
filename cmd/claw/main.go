// cmd/claw/main.go
package main

import (
	"fmt"
	"os"
)

const usage = `雪茄: 从零打造的 Harness Agent

用法:
  claw <command> [选项]

命令:
  run        在本地工作区执行一次性任务，结束后输出耗时与花费
  serve      启动飞书 / 企业微信机器人服务
  agentops   启动运维机器人：ops 审批策略，工作区须包含 AGENTS.md

选项:
  -h, --help
        显示帮助

使用 "claw <command> -h" 查看该命令的全部选项。`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	switch os.Args[1] {
	case "run":
		os.Exit(runTask(os.Args[2:]))
	case "serve":
		runServe(os.Args[2:])
	case "agentops":
		runAgentOps(os.Args[2:])
	case "-h", "--help", "help":
		fmt.Println(usage)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n\n%s\n", os.Args[1], usage)
		os.Exit(2)
	}
}
