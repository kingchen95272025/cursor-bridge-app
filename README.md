# cursor-bridge-app

Cursor Bridge 远程控制的 Android 客户端（Mygo 实现），一个 App 连接多台电脑上的桥接执行服务。

- **方案**：方案 A —— Mygo Go 原生壳 + WebView 直接加载各机器现有的远程控制网页（网页端保留；除已确认的页面 `?shell=1` 壳模式小改外，服务端零改动）。
- **应用**：`Cursor Bridge`（包名 `com.cursorbridge.app`），minSdk 26，发布仅 arm64-v8a，Release 仅支持 HTTPS 地址。
- **状态**：方案定稿，关键决策已确认（2026-12-31，见 [docs/design.md](docs/design.md) §13），待实施（Phase 0 Spike 未开始）。
- **方案文档**：[docs/design.md](docs/design.md)

## 关联仓库

- 服务端（执行服务 / 远程控制网页）：`../magpie-agent-cursor-bridge-enhanced`（`control/execution-server.js`，默认端口 3590）
- Mygo 框架：<https://github.com/egoist/mygo>

## 开发环境（规划）

- Go 1.27.3+
- Mygo CLI 与 Android 工具链：Android Studio（SDK + NDK）、JDK 17+、adb / 模拟器
- 一台 Android 真机（Phase 0 Spike 必需）

常用命令（实施阶段）：

```sh
mygo doctor
mygo dev -platform android
mygo build -platform android
```
