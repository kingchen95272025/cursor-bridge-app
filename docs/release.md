# 版本号规则与发版流程

> 与桥接项目（`magpie-agent-cursor-bridge-enhanced`）同一套版本进制；每次发版先跑脚本自动递增版本号。返回 [README](../README.md)。

## 版本号规则

- 版本号是「主.次.修订」三段（如 `0.2.1`），每段从 0 递增，各有上限：**修订号 ≤ 99、次版本号 ≤ 9**。
- 到上限自动进位：`0.2.99` 的下一个版本是 `0.3.0`（不是 `0.2.100` 或 `0.4.0`）；`0.9.99` → `1.0.0`。
- **单一来源**：`mygo.json` 的 `version`。Android 的 versionName / versionCode（`mygo build` 生成）与设置页 Hero 的版本 pill、「检查更新」的当前版本都由 `mygo.App.Version()` 读取它。

## 每次发版：自动递增

发版第一步在仓库根目录执行：

```sh
scripts/bump-version.sh            # 修订号 +1（0.2.1 → 0.2.2；修订号满 99 自动进 0.3.0）
scripts/bump-version.sh minor      # 次版本 +1（0.2.1 → 0.3.0；次版本满 9 自动进主版本）
scripts/bump-version.sh 0.2.1      # 显式指定版本（校验次≤9、修订≤99）
scripts/bump-version.sh --dry-run  # 只打印结果，不写文件
```

脚本只改 `mygo.json`；`README.md` 的「状态 / 发布」一节里写死的当前版本与 Release 链接随后手动同步。

## 发版步骤

1. **递增版本**：`scripts/bump-version.sh`（或显式 `scripts/bump-version.sh X.Y.Z`）。
2. **测试与构建**：`go test ./...`；`go tool mygo build -platform android/arm64` → `build/android/cursor-bridge-<版本>.apk` / `.aab`。
3. **提交并打 tag**：`git commit -am "chore(release): 发布 <版本>"`；`git tag -a v<版本> -m "<版本>（主题）"`。
4. **推送**：用 PAT 的一次性 URL 推送（见桥接项目的发版说明），推完 `git fetch origin --tags`。
5. **GitHub Release**：`POST /repos/kingchen95272025/cursor-bridge-app/releases`，`tag_name: v<版本>`、`name`（中文标题）、`body`（更新说明）、`make_latest: "true"`（字符串）；上传 `cursor-bridge-<版本>.apk` 与 `.aab`。
6. **同步 README**：「状态 / 发布」更新为当前版本与 Release 链接。

## 应用内更新与版本比较

设置页「检查更新」拉 `releases/latest`（`internal/app/update.go`），把 `tag_name` 与 `mygo.App.Version()` 比较：去 `v` 前缀、忽略 `-`/`+` 后缀，按「主.次.修订」逐段数字比较。发布新 Release 后，旧版 App 的「检查更新」即可发现新版本并下载安装。
