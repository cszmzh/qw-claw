# qw-claw

从 0 到 1 实现 Harness Agent，接入企业微信。

## 项目简介

本项目旨在实现一个自主决策的 Harness Agent，通过企业微信机器人进行交互。核心思路是让 Agent 在 MainLoop 中循环执行「感知 - 决策 - 行动」，调用工具完成用户下达的任务，并借助上下文管理控制 Token、动态组装 Prompt，最终通过企业微信回调与用户进行对话。

## 目录结构

```
qw-claw/
├── cmd/
│   ├── claw/
│   │   └── main.go             # 程序入口
│   └── bench/
│       └── main.go             # 跑分入口
├── internal/
│   ├── engine/                 # MainLoop 核心实现
│   ├── eval/                   # 自动化评估（Benchmark）
│   ├── provider/               # 大模型接口抽象与具体厂商 SDK 实现
│   ├── context/                # Token 监控、Prompt 动态组装
│   ├── tools/                  # 工具注册表、Middleware、基础极简工具(bash/edit等)
│   ├── memory/                 # 基于文件系统的记忆状态存取
│   └── qw/                     # 企业微信机器人交互回调
├── go.mod
└── README.md
```

## 快速开始

```bash
cp .env.example .env
# 可选：挂载 MCP 工具，格式与 Cursor / CodeBuddy 的 mcp.json 一致
cp mcp.example.json mcp.json
go run cmd/claw/main.go
```

## 跑分（Benchmark）

```bash
# 复用 .env 中的 API_KEY / LLM_*；-model 可选，须在 LLM_MODEL / LLM_MODELS 中；AGENT_MODE 默认 fast
go run ./cmd/bench [-model xxx]
```

每个用例在 `workspace/bench/<用例ID>_<时间戳>/` 下独立运行：先执行 SetupScript 准备靶机，再让 Agent 在 MaxTurns 轮内完成任务，最后以 ValidateScript 的退出码判卷。结束后输出通过率、Token 与花费汇总，存在失败用例时以退出码 1 结束。工作区与 `.claw/traces` 会保留，便于复盘。

## 模块说明

- **engine**：Agent 主循环，负责驱动整个「感知 - 决策 - 行动」流程。
- **provider**：抽象大模型接口，并实现具体厂商的 SDK 接入。
- **eval**：微型 Benchmark 框架，为每个用例分配隔离工作区与独立会话，调度 engine 与 tools，借助 observability 统计成本并自动判卷。
- **context**：管理上下文，负责 Token 监控与 Prompt 动态组装。
- **tools**：工具注册表与中间件，内置 bash、edit 等基础极简工具；支持通过根目录 `mcp.json` 零代码挂载 MCP Server（Streamable HTTP）的工具。
- **memory**：基于文件系统实现记忆状态的持久化存取。
- **qw**：企业微信机器人的消息回调与交互处理。