# qw-claw

从 0 到 1 实现 Harness Agent「雪茄」，接入企业微信与飞书。

## 项目简介

雪茄在 MainLoop 里循环执行「感知 - 决策 - 行动」：调用工具完成任务，用上下文压缩和动态 Prompt 控制 Token，再把进度和结果发回聊天。本地可以用 `go run ./cmd/claw run` 跑一次任务或进入交互模式，也可以用 `go run ./cmd/claw serve` 把同一套引擎接到企业微信、飞书；`go run ./cmd/claw serve ops` 按运维工作区和 ops 审批策略启动。

## 目录结构

```
qw-claw/
├── cmd/
│   ├── claw/
│   │   ├── main.go             # 入口：run / serve
│   │   ├── run.go              # 本地单次任务 / 交互模式
│   │   └── serve.go            # 飞书 / 企微机器人，可按工作区名启动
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
│   └── ops/                    # 运维工作区（claw serve ops）：守则、排障技能、演练靶机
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

### CLI

```bash
# 单次任务：执行完输出耗时与花费后退出
go run ./cmd/claw run -dir ./workspace -prompt "帮我看一下 workspace 里有哪些文件"

# 交互模式：不给任务描述，在终端里持续输入，同一会话保留上下文
go run ./cmd/claw run -dir ./workspace
```

交互模式下每行是一条任务，`/model`、`/mode`、`/new`、`/cost`、`/help` 与聊天里的用法相同，切换在下一条任务生效。`/exit`、`/quit` 或 Ctrl+D 退出并输出会话累计花费。任务执行中按 Ctrl+C 只中断当前任务，再按一次强制退出。高危操作仍在执行时以 y/N 确认，不使用 `/approve`。stdin 不是终端（如管道输入）时不进入交互模式。

| 选项 | 说明 |
| --- | --- |
| `-prompt` | 任务描述，也可直接写在参数末尾；省略时进入交互模式 |
| `-dir` | 工作区目录，默认当前目录；`<dir>/mcp.json` 存在时挂载 MCP 工具 |
| `-session` | 会话 ID，用于 Trace 文件命名与审批隔离（会话不落盘，暂不支持断点续传） |
| `-model` | 模型，须在 `LLM_MODEL` / `LLM_MODELS` 中 |
| `-mode` | `fast` / `think` / `plan`，默认取 `AGENT_MODE`，未设置时为 `fast` |
| `-max-turns` | 单次任务的最大轮数，0 表示不限制 |
| `-policy` | 审批策略 `default` / `ops`。`default` 只拦截破坏性 bash；`ops` 下文件改写与服务启停都需审批 |
| `-yolo` | 跳过高危操作审批；默认在终端询问 y/N |
| `-quiet` | 隐藏引擎日志，只保留彩色 Reporter 输出（设置 `NO_COLOR` 可关闭颜色） |

单次任务结束后输出总耗时、Token 与花费。每条任务的执行链路保存在 `<dir>/.claw/traces`。

### 机器人服务

```bash
# .env 中打开 WECOM_ENABLED 或 FEISHU_ENABLED，并填好对应凭据
go run ./cmd/claw serve                # 工作区 ./workspace，default 审批策略
go run ./cmd/claw serve ops            # 工作区 ./workspace/ops，ops 审批策略
go run ./cmd/claw serve contest        # 工作区 ./workspace/contest（需先建好并放入 AGENTS.md），default 审批策略
go run ./cmd/claw serve ops -model hy4 -mode think   # 启动时指定模型与模式
```

| 选项 | 说明 |
| --- | --- |
| 工作区名 | 可选，只能写在选项之前。使用 `workspace/<工作区名>`，该目录缺少 `AGENTS.md` 时拒绝启动 |
| `-dir` | 直接指定工作区目录，优先于工作区名，同样要求包含 `AGENTS.md` |
| `-model` | 新会话默认模型，须在 `LLM_MODEL` / `LLM_MODELS` 中，默认 `LLM_MODEL` |
| `-mode` | 新会话默认模式，默认取 `AGENT_MODE`，未设置时为 `fast` |
| `-policy` | 审批策略 `default` / `ops`。未指定时，工作区名与策略同名则用该策略，否则用 `default` |
| `-feishu-addr` | 飞书回调监听地址，默认 `:48080` |

飞书回调路径是 `/webhook/feishu/event`。企业微信走 WebSocket 长连接。两个开关都没打开时进程会直接退出。同一份 `.env` 的机器人凭据同一时间只能给一个 `serve` 进程用。

任务规则全部来自工作区：`AGENTS.md` 写角色和红线，`.claw/skills/*/SKILL.md` 写操作步骤，主智能体和子智能体都按它们执行。要支持一类新任务，新建 `workspace/<名字>/AGENTS.md`（按需加技能），再执行 `claw serve <名字>`，不用改代码。审批策略只有 `default` 和 `ops` 两种，在 `internal/approval/policy.go` 中定义。

可选 `workspace/projects.json`，把会话 ID 路由到不同工作区，格式为 `{"wecom:chat-id": "/path/to/repo"}`。未配置的会话使用 `workspace`。审批策略整个进程只有一份，始终按启动时的工作区生效。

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

## 运维机器人

```bash
go run ./cmd/claw serve ops -mode fast
```

- **工作区**：`workspace/ops`。人格来自 `AGENTS.md`，排障步骤来自 `.claw/skills/ops_troubleshoot/SKILL.md`。
- **审批策略**：`ops`。`write_file`、`edit_file`，以及 bash 里的 `nginx -s`、`systemctl`、`kill` / `pkill` / `killall` 都会挂起，等待 `/approve` 或 `/reject`。企微上是按钮卡片。
- **模式**：建议 `fast`。`plan` 会反复写 `PLAN.md` / `TODO.md`，在 ops 策略下每次都要审批。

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

### SWE-bench Lite

`scripts/swebench-lite.sh` 跑 SWE-bench Lite 的 test 集（300 题）。传入 `instance_id` 即可：脚本从 `data/swebench/lite/test.jsonl` 取题面，把目标仓库克隆到 `/tmp/swebench/repos/` 并重置到该题的 `base_commit`，再跑 Agent、收补丁、评分。同一条命令再跑会接着上次：已有评分的题跳过，只有补丁、评分中断的题只补评分。`--force` 忽略这些结果，把传入的题从头再跑。

```bash
# 首次运行会在 output/swebench/.venv 安装评分器；本机还需能跑 Docker

scripts/swebench-lite.sh --list
scripts/swebench-lite.sh pallets__flask-4045
scripts/swebench-lite.sh pallets__flask-4045 psf__requests-1724
scripts/swebench-lite.sh --force pallets__flask-4045

# 按顺序跑完 test 集 300 题
scripts/swebench-lite.sh $(python3 -c '
import json
for line in open("data/swebench/lite/test.jsonl"):
    print(json.loads(line)["instance_id"])
')
```

模型配置复用 `.env` 里的 `API_KEY` 和 `LLM_*`。Agent 以 `-yolo` 运行，不设轮数上限。只认 test 集里的 `instance_id`，dev 题会直接拒绝，也不计入 Lite 分数。一次调用只评传入的题；全量命令会逐题评分，Lite 总分是 300 道里 resolved 的数量除以 300。中途某题克隆或评分失败时，脚本停在该题；再次执行同一条命令会从这题继续。正常结束或中途停下时都会打印成绩单：模型、Agent 名、已评分数量、resolved 跑分，以及 unresolved、空补丁和还没开始的题数。同一题有多次评分时只取最新一次。

| 路径 | 内容 |
| --- | --- |
| `output/swebench/prompts/<id>.md` | 抽出的题面 |
| `output/swebench/preds/<id>.jsonl` | 提交给 harness 的补丁 |
| `output/swebench/logs/run_evaluation/<run_id>/雪茄/<id>/report.json` | 这一题是否 resolved |
| `output/swebench/reports/雪茄.<run_id>.json` | 本次评分总表 |

## 模块说明

- **engine**：主循环。首轮可慢思考，然后带工具行动；没有工具调用时结束。子智能体走单独的循环：每个子智能体独立完成一个问题，读同一工作区的 `AGENTS.md` 与技能，可以改文件但不能再派子智能体；同一回复里的多个子智能体并发执行，不设上限。
- **provider**：按 `LLM_MESSAGE_FORMAT` 选择 OpenAI 或 Anthropic 请求格式，多个模型放在一个池里。
- **context**：按工作区组装 System Prompt，加载 `AGENTS.md`；`.claw/skills/*/SKILL.md` 只把名称和触发条件写进提示，正文在模型调用 `skill` 时才加载；上下文过长时压缩早期工具输出。
- **tools**：内置 `bash`、`read_file`、`write_file`、`edit_file`、`skill`、`spawn_subagent`。工作区有 `mcp.json` 时，按 Streamable HTTP 挂载 MCP 工具。
- **approval**：工具执行前按策略拦截。`default` 拦截 `rm -r`、`sudo`、`drop`、重定向写入 `.go`；`ops` 额外拦截文件改写和服务启停。
- **command**：与平台无关的 `/` 指令，由企微、飞书各自渲染成卡片或文本。
- **robot**：把引擎的慢思考、工具状态和正文发回对应会话。
- **observability**：记录每次模型调用的耗时、Token 和花费，并把本次 Run 的 Trace 写到工作区。
- **eval**：给每个用例独立工作区，跑完后用脚本判卷。
