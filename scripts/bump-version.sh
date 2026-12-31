#!/usr/bin/env bash
# bump-version.sh — 按项目版本规则递增 mygo.json 的 version。
#
# 版本号规则（与桥接项目一致）：主.次.修订，每段从 0 递增并有上限——
# 修订号最多 99、次版本号最多 9；到上限后自动进位（0.2.99 → 0.3.0）。
#
# 用法：
#   scripts/bump-version.sh                 # 自动递增修订号（遇上限自动进位）
#   scripts/bump-version.sh minor|major     # 递增次/主版本（次版本升满自动进主）
#   scripts/bump-version.sh 0.2.1           # 显式指定版本号
#   scripts/bump-version.sh --dry-run ...   # 只打印，不写文件
set -euo pipefail
cd "$(dirname "$0")/.."

dry=0
args=()
for a in "$@"; do
  case "$a" in
    --dry-run) dry=1 ;;
    -h|--help) sed -n '2,12p' "$0"; exit 0 ;;
    *) args+=("$a") ;;
  esac
done

python3 - "$dry" "${args[@]:-}" <<'PY'
import json, re, sys

dry = sys.argv[1] == "1"
arg = sys.argv[2] if len(sys.argv) > 2 else ""

with open("mygo.json", encoding="utf-8") as f:
    raw = f.read()
cur = json.loads(raw)["version"]

m = re.fullmatch(r"(\d+)\.(\d+)\.(\d+)", cur)
if not m:
    sys.exit(f"mygo.json 的 version 格式无法识别：{cur!r}")
major, minor, patch = map(int, m.groups())

def advance(major, minor, patch, level):
    if level == "patch":
        patch += 1
        if patch > 99:
            patch, level = 0, "minor"
    if level == "minor":
        minor += 1
        patch = 0
        if minor > 9:
            minor, level = 0, "major"
    if level == "major":
        major, minor, patch = major + 1, 0, 0
    return major, minor, patch

if not arg:
    major, minor, patch = advance(major, minor, patch, "patch")
    new = f"{major}.{minor}.{patch}"
elif arg in ("patch", "minor", "major"):
    major, minor, patch = advance(major, minor, patch, arg)
    new = f"{major}.{minor}.{patch}"
elif re.fullmatch(r"\d+\.\d+\.\d+", arg):
    _, mn, pt = (int(x) for x in arg.split("."))
    if mn > 9 or pt > 99:
        sys.exit(f"版本号越界（次≤9、修订≤99）：{arg}")
    new = arg
else:
    sys.exit("用法：scripts/bump-version.sh [patch|minor|major|X.Y.Z] [--dry-run]")

# 原地替换 version 字段，保留 mygo.json 原排版。
updated, n = re.subn(r'("version"\s*:\s*")[^"]*(")', lambda mm: mm.group(1) + new + mm.group(2), raw, count=1)
if n != 1:
    sys.exit("mygo.json 里找不到 version 字段")

if dry:
    print(f"{cur} -> {new} (dry-run)")
else:
    with open("mygo.json", "w", encoding="utf-8") as f:
        f.write(updated)
    print(f"{cur} -> {new}")
PY
