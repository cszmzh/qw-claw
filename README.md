# qw-claw

从 0 到 1 实现 Harness Agent「雪茄」，接入企业微信与飞书。

## 项目简介

雪茄在 MainLoop 里循环执行「感知 - 决策 - 行动」：调用工具完成任务，用上下文压缩和动态 Prompt 控制 Token，再把进度和结果发回聊天。本地可以用 `go run ./cmd/claw run` 跑一次任务，也可以用 `go run ./cmd/claw serve` 或 `go run ./cmd/claw agentops` 把同一套引擎接到企业微信、飞书。

## 目录结构

```
qw-claw/
├── cmd/
│   ├── claw/
│   │   ├── main.go             # 入口：run / serve / agentops
│   │   ├── run.go              # 本地单次任务
│   │   ├── serve.go            # 飞书 / 企微机器人
│   │   └── agentops.go         # 运维机器人（ops 审批策略）
│   └── bench/
│       └── main.go             # 跑分入口
├── internal/
│   ├── app/                    # 装配模型池、工具、MCP、引擎与机器人服务
│   ├── engine/                 # MainLoop、会话、子智能体循环
│   ├── provider/               # 模型接口，OpenAI / Anthropic 消息格式
│   ├── context/                # Prompt 组装、上下文压缩、技能加载、错误恢复
│   ├── tools/                  # bash / read / write / edit、子智能体、MCP
│   ├── approval/               # 高危操作审批（default / ops）
│   ├── command/                # 聊天指令：/model /mode /new /cost /approve
│   ├── robot/
│   │   ├── wecom/              # 企业微信长连接
│   │   └── feishu/             # 飞书事件回调
│   ├── observability/          # Trace、Token 与花费
│   ├── eval/                   # Benchmark 调度与判卷
│   └── schema/                 # 消息、工具定义与错误码
├── workspace/                  # go run ./cmd/claw serve 的默认工作区
│   ├── AGENTS.md
│   ├── .claw/skills/           # 技能，每个技能一个 SKILL.md
│   └── ops/                    # AgentOps 工作区：守则、排障技能、演练靶机
├── .env.example
├── mcp.example.json
├── go.mod
└── README.md
```

## 快速开始

```bash
cp .env.example .env
# 填入 API_KEY、LLM_MODEL、LLM_BASE_URL

# 可选：在工作区挂载 MCP，格式与 Cursor / CodeBuddy 的 mcp.json 一致
cp mcp.example.json workspace/mcp.json
```

`.env` 里至少要有：

| 变量 | 说明 |
| --- | --- |
| `API_KEY` | 模型密钥 |
| `LLM_MESSAGE_FORMAT` | `openai` 或 `anthropic` |
| `LLM_MODEL` | 默认模型 |
| `LLM_BASE_URL` | API 地址 |
| `LLM_MODELS` | 聊天里 `/model` 可切换的模型，逗号分隔；`LLM_MODEL` 会自动加入 |
| `AGENT_MODE` | 新会话默认模式：`fast` / `think` / `plan`，默认 `fast` |

### CLI 单次任务

```bash
go run ./cmd/claw run -dir ./workspace -prompt "帮我看一下 workspace 里有哪些文件"
```

| 选项 | 说明 |
| --- | --- |
| `-prompt` | 任务描述，也可直接写在参数末尾 |
| `-dir` | 工作区目录，默认当前目录；`<dir>/mcp.json` 存在时挂载 MCP 工具 |
| `-session` | 会话 ID，用于 Trace 文件命名与审批隔离（会话不落盘，暂不支持断点续传） |
| `-model` | 模型，须在 `LLM_MODEL` / `LLM_MODELS` 中 |
| `-mode` | `fast` / `think` / `plan`，默认取 `AGENT_MODE`，未设置时为 `fast` |
| `-max-turns` | 最大轮数，0 表示不限制 |
| `-policy` | 审批策略 `default` / `ops`。`default` 只拦截破坏性 bash；`ops` 下文件改写与服务启停都需审批 |
| `-yolo` | 跳过高危操作审批；默认在终端询问 y/N |
| `-quiet` | 隐藏引擎日志，只保留彩色 Reporter 输出（设置 `NO_COLOR` 可关闭颜色） |

结束后输出总耗时、Token 与花费。执行链路保存在 `<dir>/.claw/traces`。

### 机器人服务

```bash
# .env 中打开 WECOM_ENABLED 或 FEISHU_ENABLED，并填好对应凭据
go run ./cmd/claw serve
```

工作区固定为 `./workspace`。飞书监听 `:48080`，回调路径是 `/webhook/feishu/event`。企业微信走 WebSocket 长连接。两个开关都没打开时进程会直接退出。

可选 `workspace/projects.json`，把会话 ID 路由到不同工作区，格式为 `{"wecom:chat-id": "/path/to/repo"}`。未配置的会话使用 `workspace`。

聊天里可用的指令：

| 指令 | 作用 |
| --- | --- |
| `/help` | 查看指令 |
| `/model` | 查看或切换模型，下一条消息生效 |
| `/mode` | 查看或切换 `fast` / `think` / `plan` |
| `/new` | 清空历史，保留当前模型与模式 |
| `/cost` | 查看本会话 Token 与花费 |
| `/approve <ID>` | 批准一次高危操作 |
| `/reject <ID>` | 拒绝一次高危操作 |

企微的模型、模式切换和高危审批会发成按钮卡片。飞书暂无卡片回调，同一内容以文本指令返回。聊天里先发模型的第一句说明，任务结束后再发最终回复。工具参数、执行成败和中途进度只出现在运行 `serve` 的终端日志里。慢思考仍会在聊天里提示一句。

## AgentOps 运维机器人

```bash
go run ./cmd/claw agentops -dir workspace/ops -mode fast -feishu-addr :48080
```

`agentops` 与 `serve` 共用 `.env` 里的机器人凭据，**二选一运行**。区别是：

- **工作区**：默认 `workspace/ops`。人格来自 `AGENTS.md`，排障步骤来自 `.claw/skills/ops_troubleshoot/SKILL.md`。缺少 `AGENTS.md` 时拒绝启动。
- **审批策略**：`ops`。`write_file`、`edit_file`，以及 bash 里的 `nginx -s`、`systemctl`、`kill` / `pkill` / `killall` 都会挂起，等待 `/approve` 或 `/reject`。企微上是按钮卡片。
- **默认模式**：`fast`，不读取 `AGENT_MODE`。`plan` 会反复写 `PLAN.md` / `TODO.md`，在 ops 策略下每次都要审批。

演练靶机把 `workspace/ops/nginx.conf` 第 5 行写成了 `locat`。`error.log` 前面是噪音，末尾是 `[emerg]`。在聊天里发送「服务 502 了，帮我排查一下」，Agent 会按技能看日志尾部、读配置、申请审批后修改文件，再申请执行 `nginx -s reload`。不接机器人时可以在终端演练：

```bash
go run ./cmd/claw run -dir workspace/ops -policy ops -mode think -prompt "服务 502 了，帮我排查一下"
```

演练会改写 `nginx.conf`，结束后用 `git checkout workspace/ops` 复位。

## 跑分（Benchmark）

```bash
# 复用 .env 中的 API_KEY / LLM_*；-model 可选，须在 LLM_MODEL / LLM_MODELS 中
go run ./cmd/bench -model hy4-flash
```

每个用例在 `workspace/bench/<用例ID>_<时间戳>/` 下独立运行：先执行 SetupScript 准备靶机，再让 Agent 在 MaxTurns 轮内完成任务，最后以 ValidateScript 的退出码判卷。结束后输出通过率、Token 与花费。有失败用例时进程以退出码 1 结束。工作区和 `.claw/traces` 会保留。

## 模块说明

- **engine**：主循环。首轮可慢思考，然后带工具行动；没有工具调用时结束。子智能体走单独的受限循环。
- **provider**：按 `LLM_MESSAGE_FORMAT` 选择 OpenAI 或 Anthropic 请求格式，多个模型放在一个池里。
- **context**：按工作区组装 System Prompt，加载 `AGENTS.md` 和 `.claw/skills/*/SKILL.md`；上下文过长时压缩早期工具输出。
- **tools**：内置 `bash`、`read_file`、`write_file`、`edit_file`、`spawn_subagent`。工作区有 `mcp.json` 时，按 Streamable HTTP 挂载 MCP 工具。
- **approval**：工具执行前按策略拦截。`default` 拦截 `rm -r`、`sudo`、`drop`、重定向写入 `.go`；`ops` 额外拦截文件改写和服务启停。
- **command**：与平台无关的 `/` 指令，由企微、飞书各自渲染成卡片或文本。
- **robot**：把引擎的慢思考、工具状态和正文发回对应会话。
- **observability**：记录每次模型调用的耗时、Token 和花费，并把本次 Run 的 Trace 写到工作区。
- **eval**：给每个用例独立工作区，跑完后用脚本判卷。
