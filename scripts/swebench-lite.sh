#!/usr/bin/env bash
# 用雪茄重复跑 SWE-bench Lite 的 test 集（300 题）。
# 同一条命令再跑会接着上次：已评分的题跳过，只有补丁的题只补评分。
# --force 忽略已有结果，把传入的题从头再跑一遍。
#
# 用法:
#   scripts/swebench-lite.sh --list
#   scripts/swebench-lite.sh pallets__flask-4045
#   scripts/swebench-lite.sh pallets__flask-4045 psf__requests-1724
#   scripts/swebench-lite.sh --force pallets__flask-4045
#
# 题面和评分都用 data/swebench/lite/test.jsonl，不要把这个目录设成 Agent 的工作区。
# 评分只覆盖本次传入的题。Lite 总分是 300 道全部 resolved 后除以 300。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

DATASET="$ROOT/data/swebench/lite/test.jsonl"
# Agent 名。SWE-bench 用它做结果目录；模型名是启动 Agent 时的 LLM_MODEL。旧报告仍认 qw-claw
AGENT_NAME="雪茄"
# harness 的日志目录写死为当前目录下的 logs/run_evaluation，所以评分时切到这里
OUT="$ROOT/output/swebench"
PREDS="$OUT/preds"
WORK=/tmp/swebench

if [[ ! -f "$DATASET" ]]; then
  echo "缺少 $DATASET" >&2
  exit 1
fi

FORCE=0
if [[ "${1:-}" == "--force" ]]; then
  FORCE=1
  shift
fi

if [[ $# -lt 1 ]]; then
  echo "用法: scripts/swebench-lite.sh [--force] <instance_id> [instance_id...]" >&2
  echo "      scripts/swebench-lite.sh --list" >&2
  exit 2
fi

if [[ "$1" == "--list" ]]; then
  python3 -c '
import json, sys
from collections import Counter
rows = [json.loads(line) for line in open(sys.argv[1])]
counts = Counter(row["repo"] for row in rows)
print(f"test {len(rows)}")
for repo, n in counts.most_common():
    print(f"{n:4d} {repo}")
print("---")
for row in rows:
    print(row["instance_id"])
' "$DATASET"
  exit 0
fi

mkdir -p "$PREDS" "$OUT/prompts" "$OUT/reports" "$WORK/repos"

# 评分器放在独立环境里。当前解释器的 numpy 1.24 带不动 pandas，
# 不能等到第一题跑完、导入 harness 时才失败。
VENV="$OUT/.venv"
PY="$VENV/bin/python"
if ! "$PY" -c 'import swebench.harness.run_evaluation' >/dev/null 2>&1; then
  echo ">>> 准备评分环境 $VENV"
  python3 -m venv "$VENV"
  "$PY" -m pip install -U pip
  "$PY" -m pip install swebench
fi
if ! "$PY" -c 'import swebench.harness.run_evaluation' >/dev/null 2>&1; then
  echo "评分环境仍无法导入 swebench.harness.run_evaluation" >&2
  "$PY" -c 'import swebench.harness.run_evaluation'
  exit 1
fi
if ! docker info >/dev/null 2>&1; then
  echo "评分需要 Docker，请先启动 Docker" >&2
  exit 1
fi

# 同一题有多次评分时只保留时间戳最新的一份
print_scorecard() {
  local model="${LLM_MODEL:-}"
  if [[ -z "$model" && -f "$ROOT/.env" ]]; then
    model="$(sed -n 's/^LLM_MODEL=//p' "$ROOT/.env" | head -1 | tr -d "\"'" | tr -d '[:space:]')"
  fi
  SCORE_MODEL="$model" python3 - "$DATASET" "$OUT" "$AGENT_NAME" <<'PY'
import json, os, re, sys
from pathlib import Path

dataset, out, agent_name = sys.argv[1:]
report_dir = Path(out) / "reports"
pred_dir = Path(out) / "preds"
model = os.environ.get("SCORE_MODEL") or "(未设置 LLM_MODEL)"
ids = [json.loads(line)["instance_id"] for line in open(dataset) if line.strip()]
all_ids = set(ids)

def classify(row, instance_id):
    groups = (
        ("错误", row.get("error_ids")),
        ("基础设施失败", row.get("infra_failure_ids")),
        ("空补丁", row.get("empty_patch_ids")),
        ("resolved", row.get("resolved_ids")),
        ("unresolved", row.get("unresolved_ids")),
        ("已评分", row.get("completed_ids")),
    )
    for label, found in groups:
        if instance_id in (found or []):
            return label
    return None

latest = {}
if report_dir.is_dir():
    for path in list(report_dir.glob(f"{agent_name}.lite-*.json")) + list(report_dir.glob("qw-claw.lite-*.json")):
        match = re.search(r"-(\d{14})\.json$", path.name)
        stamp = match.group(1) if match else "0"
        try:
            row = json.loads(path.read_text())
        except json.JSONDecodeError:
            continue
        seen = set()
        for key in ("error_ids", "infra_failure_ids", "empty_patch_ids", "resolved_ids", "unresolved_ids", "completed_ids"):
            seen.update(row.get(key) or [])
        for instance_id in seen:
            if instance_id not in all_ids:
                continue
            label = classify(row, instance_id)
            prev = latest.get(instance_id)
            if label and (prev is None or stamp >= prev[0]):
                latest[instance_id] = (stamp, label)

counts = {}
for _, label in latest.values():
    counts[label] = counts.get(label, 0) + 1
scored = len(latest)
resolved = counts.get("resolved", 0)
total = len(ids)
pending = 0
if pred_dir.is_dir():
    for path in pred_dir.glob("*.jsonl"):
        if path.stem in all_ids and path.stem not in latest:
            pending += 1
not_started = total - scored - pending

def rate(n):
    return f"{n}/{total} = {n / total:.2%}" if total else f"{n}/0"

print("========== SWE-bench Lite 成绩单 ==========")
print(f"模型: {model}")
print(f"Agent: {agent_name}")
print(f"题目: {total}")
print(f"已评分: {rate(scored)}")
print(f"resolved: {rate(resolved)}")
print(f"unresolved: {counts.get('unresolved', 0)}")
print(f"空补丁: {counts.get('空补丁', 0)}")
print(f"基础设施失败: {counts.get('基础设施失败', 0)}")
print(f"错误: {counts.get('错误', 0)}")
print(f"待评分: {pending}")
print(f"未开始: {not_started}")
print("==========================================")
PY
}
trap 'print_scorecard || true' EXIT

# 已有 harness 总表且该题在 completed_ids 里，视为这一题已经评完
done_report() {
  python3 - "$OUT/reports" "$1" "$AGENT_NAME" <<'PY'
import json, sys
from pathlib import Path
report_dir, want, agent_name = sys.argv[1:]
root = Path(report_dir)
if not root.is_dir():
    raise SystemExit(0)
paths = sorted(root.glob(f"{agent_name}.lite-*.json")) + sorted(root.glob("qw-claw.lite-*.json"))
for path in paths:
    try:
        row = json.loads(path.read_text())
    except json.JSONDecodeError:
        continue
    if want in row.get("completed_ids", []):
        print(path)
        break
PY
}

for id in "$@"; do
  if [[ "$FORCE" -eq 0 ]]; then
    report="$(done_report "$id")"
    if [[ -n "$report" ]]; then
      echo ">>> 跳过 $id，已有评分 $report"
      continue
    fi
  fi

  pred="$PREDS/$id.jsonl"
  if [[ "$FORCE" -eq 0 && -f "$pred" ]] && python3 -c '
import json, sys
row = json.loads(open(sys.argv[1]).read())
raise SystemExit(0 if row.get("instance_id") == sys.argv[2] and "model_patch" in row else 1)
' "$pred" "$id"; then
    echo ">>> 补评分 $id，沿用 $pred"
  else
  prompt="$OUT/prompts/$id.md"
  meta="$(python3 - "$DATASET" "$id" "$prompt" <<'PY'
import json, sys
path, want, prompt_path = sys.argv[1:]
found = None
with open(path) as f:
    for line in f:
        row = json.loads(line)
        if row["instance_id"] == want:
            found = row
            break
if found is None:
    raise SystemExit(f"test split 中没有 {want}。dev 题不计入 Lite 分数。")
with open(prompt_path, "w") as out:
    out.write(found["problem_statement"])
print(found["repo"])
print(found["base_commit"])
PY
)"
  repo="$(printf '%s\n' "$meta" | sed -n '1p')"
  base="$(printf '%s\n' "$meta" | sed -n '2p')"
  slug="${repo//\//__}"
  dest="$WORK/repos/$slug"

  if [[ ! -d "$dest/.git" ]]; then
    git clone "https://github.com/$repo" "$dest"
  fi
  if ! git -C "$dest" cat-file -e "$base^{commit}" 2>/dev/null; then
    git -C "$dest" fetch origin
  fi
  # 重复跑同一题时，先丢掉上次的修改和 .claw trace
  git -C "$dest" reset --hard "$base"
  git -C "$dest" clean -fdx

  echo ">>> Agent $id  仓库 $repo @ $base"
  set +e
  go run ./cmd/claw run \
    -dir "$dest" \
    -session "$id" \
    -yolo \
    -prompt "$(cat "$prompt")"
  claw_status=$?
  set -e
  echo ">>> claw exit $claw_status"

  # 已跟踪文件的修改和新文件都收进补丁；.claw 是 trace，不能带上。
  # 不能用 patch="$(git diff)"：命令替换会删掉末尾换行，git apply 会报 corrupt patch。
  git -C "$dest" add -A
  git -C "$dest" reset -q -- .claw
  pred="$PREDS/$id.jsonl"
  git -C "$dest" diff --cached "$base" | python3 -c '
import json, sys
patch = sys.stdin.read()
instance_id, path, agent_name = sys.argv[1:]
row = {
    "instance_id": instance_id,
    "model_name_or_path": agent_name,
    "model_patch": patch,
}
with open(path, "w") as f:
    f.write(json.dumps(row, ensure_ascii=False) + "\n")
print(f"patch_bytes={len(patch)} -> {path}")
' "$id" "$pred" "$AGENT_NAME"
  fi

  # 已经落盘的预测若少了末尾换行，补回去再评分。空补丁保持为空。
  python3 -c '
import json, sys
path = sys.argv[1]
with open(path) as f:
    row = json.loads(f.read())
patch = row.get("model_patch") or ""
if patch and not patch.endswith("\n"):
    row["model_patch"] = patch + "\n"
    with open(path, "w") as f:
        f.write(json.dumps(row, ensure_ascii=False) + "\n")
    print(f"restored trailing newline -> {path}")
' "$pred"

  # run_id 必须每次不同，否则 harness 会复用上一次的评分
  run_id="lite-${id}-$(date +%Y%m%d%H%M%S)"
  (
    cd "$OUT"
    "$PY" -m swebench.harness.run_evaluation \
      --dataset_name "$DATASET" \
      --split test \
      --predictions_path "$pred" \
      --instance_ids "$id" \
      --max_workers 1 \
      --report_dir "$OUT/reports" \
      --run_id "$run_id"
  )
  echo ">>> 单题: output/swebench/logs/run_evaluation/$run_id/$AGENT_NAME/$id/report.json"
  echo ">>> 总表: output/swebench/reports/$AGENT_NAME.$run_id.json"
done
