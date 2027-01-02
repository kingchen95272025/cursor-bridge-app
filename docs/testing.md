# 真机测试指南（E2E）

> 对应 `docs/design.md` §9.1 Phase 0 Spike 与 §9.5 验收清单。Android 设备通过 USB 连接本机（开发者选项 + USB 调试授权），或使用本机模拟器。

## 1. 产物与安装

- APK：`build/android/cursor-bridge-0.1.0.apk`（15.2 MB，arm64-v8a，当前 Release 构建使用 debug key 签名，已真机安装验证）
- AAB：`build/android/cursor-bridge-0.1.0.aab`（8.5 MB）
- 自动化测试请用 debug 构建：`go tool mygo build -platform android/arm64 -debug -o build/android-debug`（启用 Mygo automation 与 WebView 调试端口；Release 不启用）。
- 安装（设备出现后）：

```sh
adb devices          # macOS 新终端 PATH 已含 adb；Windows 先 export PATH="/d/Android/Sdk/platform-tools:$PATH"
adb install -r build/android/cursor-bridge-0.1.0.apk
```

- 模拟器（macOS 本机已建 AVD `cursor-bridge-api36`：API 36，arm64-v8a；第二 AVD `cursor-bridge-api36-user` 可供窗口模式并存；Windows 本机已建 AVD `cursor-bridge-api36`：API 36 / Android 16，x86_64，Pixel 7，`hw.keyboard=yes`）：

```sh
# Windows 本机：必须 -gpu host（软件渲染 SwiftShader/lavapipe 在本机模拟器上 LLVM JIT 崩溃）
export PATH="/d/Android/Sdk/platform-tools:/d/Android/Sdk/emulator:$PATH"
emulator -avd cursor-bridge-api36 -no-window -no-audio -no-boot-anim -no-snapshot -gpu host
adb wait-for-device && adb shell getprop sys.boot_completed   # 输出 1 后安装
# headless 冷启动虚拟 WiFi 可能未连上（wlan0 NO-CARRIER / ping 报 Network is unreachable）：
adb shell svc wifi enable; adb shell cmd wifi connect-network AndroidWifi open
adb shell settings put global hide_error_dialogs 1           # 软件渲染偶发 SystemUI ANR 弹窗会拦截输入
# x86_64 模拟器调试构建：临时给 mygo.json 的 android.abis 加 "amd64"
go tool mygo build -platform android/amd64 -debug -o build/android-debug
```

> 附加自测（2026-12-31）：设置页 →「发送测试通知」（首次弹通知权限 Allow 后通知栏出现「Cursor Bridge 通知测试」）；添加设备用 totp / key+totp 的 key 选「连接密钥」→ 保存时自动切到对应模式并提示（`totp_required` 自动切换）；「检查更新」→ 有新版本时显示说明与「下载并安装」→ 下载进度 → 无授权跳系统「安装未知应用」→ 允许后返回再点安装 → 系统安装器（端到端可用本地 mock：`CURSOR_BRIDGE_UPDATE_API=http://10.0.2.2:<port>` 经 debug 版 `mygo.env` 传入）。

```sh
emulator -avd cursor-bridge-api36
adb wait-for-device   # 等设备上线；再确认 adb shell getprop sys.boot_completed 输出 1，之后同真机 adb install
```

> 如果重新构建后覆盖安装：`adb install -r` 即可（同一 debug key 签名）。
> 卸载：`adb uninstall com.cursorbridge.app`。注意连接密钥存在系统 Keystore、设备列表在 App 私有目录；卸载会清空本机配置。

## 2. 两个测试后端

### A. 真实桥接（本机已运行，HTTPS 固定隧道）

- 地址：`https://tunnel-2.example.com`（Cloudflare 命名隧道 → 本机执行服务 `13590`，桥接层 0.3.80 已安装版本）
- 设备名：`Windows`（系统主机名 DESKTOP-525VKL7）
- 认证设备（在电脑控制台「远程控制 → ① 连接密钥」查看/复制）：
  - `设备 1`：`连接密钥 + 动态密码`（需要 Authenticator 动态码；可用恢复码）
  - `设备 2`：`连接密钥`（推荐先用它测登录）
- 说明：桥接层 **v0.3.80** 起执行页已含 `?shell=1` 壳模式与 `window.__bridgeShellBack()`（旧版本 <0.3.80 会降级：首页第一下返回打开网页侧栏，第二下回设备列表）。用它验证 HTTPS / 登录 / Cookie / 页面 / 文件选择 / 语音 / 多机状态与返回链路。
- ⚠ 真实桥接连着真实会话数据：**不要**在测试里随意发消息、停止运行、删除会话或改设置；只读浏览 + 登录即可（需要写操作验收时先确认会话无影响）。

### B. 隔离测试服务（仓库工作区代码，含 `?shell=1`）

- 临时数据目录：`test/tmp/home`（Windows 为 `AppData/Roaming/magpie-cursor-bridge/`，macOS 为 `.config/magpie-cursor-bridge/`，下为测试设置与 `bridge.db` 副本）
- 端口：`127.0.0.1:13591`（仅本机回环）
- 设备名：`测试机`；测试连接密钥：`test-key-0123456789abcdef`（仅测试用，key 模式）
- 启动命令（Windows 需要 `sqlite3.exe` 在 PATH，可用 Android platform-tools 自带；macOS 用系统自带 sqlite3，数据目录只认 `CURSOR_BRIDGE_HOME`）：

```sh
# Windows（原开发机）
TMP='D:/UGit/cursor-bridge-app/test/tmp/home'
cd /d/UGit/magpie-agent-cursor-bridge-enhanced
env PATH="/d/Android/Sdk/platform-tools:$PATH" \
  CURSOR_BRIDGE_HOME="$TMP" \
  APPDATA="$TMP/AppData/Roaming" \
  LOCALAPPDATA="$TMP/AppData/Local" \
  node control/execution-server.js --port 13591 --host 127.0.0.1

# macOS（本机）
TMP="$PWD/test/tmp/home"   # 在 cursor-bridge-app 仓库根目录执行
cd ../magpie-agent-cursor-bridge-enhanced
CURSOR_BRIDGE_HOME="$TMP" node control/execution-server.js --port 13591 --host 127.0.0.1
```

> macOS 上执行服务的数据目录是 `$CURSOR_BRIDGE_HOME/.config/magpie-cursor-bridge`（Windows 为 `APPDATA/...`）；`test/tmp/` 已在 .gitignore。

- 暴露 HTTPS（Android 构建只接受 `https://`）——**优先用固定测试隧道 `tunnel-test`**（Cloudflare 命名隧道 → 本机 13591，2026-12-31 上线；比 localhost.run 快且域名固定）：

```sh
cloudflared tunnel --no-autoupdate run --token "$(cat ~/.cloudflared/tunnel-test.token)"   # 后台常驻
# 把 https://tunnel-test.example.com 写入隔离设置：
# test/tmp/home/.config/magpie-cursor-bridge/bridge-settings.json 的 executionRemoteUrl = https://tunnel-test.example.com
curl -s https://tunnel-test.example.com/healthz   # {"ok":true}
```

  备用（localhost.run 临时隧道，慢且域名会变）：

```sh
ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -R 80:127.0.0.1:13591 nokey@localhost.run
# 日志中出现形如 https://<random>.app.lhr.life 的地址后，把它写入测试设置并同步：
# bridge-settings.json 的 executionRemoteUrl = <该 https 地址>
```

> 执行服务每次请求读取设置；改完 `executionRemoteUrl` 后马上生效（已 armed：`executionAccessRequired=true` + 启用的 key）。
> localhost.run 免费隧道较慢（约 1–9 秒/请求）且重连会换域名；如地址失效，重新起隧道并更新 `executionRemoteUrl`，再在 App 编辑设备地址。
> ⚠ 隔离服务的控制通道（发消息/停止/回答）仍连本机真实 Cursor Agent Host；测试只做只读页面与登录/返回验证，避免写操作。

### C. 多机验证

- 在 App 里同时添加：
  1. `https://tunnel-2.example.com`（真实桥接，key 或 key+totp）
  2. 隔离服务的 localhost.run 地址（`?shell=1` 新版页面，key 模式）
- 设备列表应显示两台；分别显示 host 名 `Windows` / `测试机`；状态在线；带「运行中/等待输入」角标时按下文刷新验证。
- 也可把隔离服务重启并换隧道地址来模拟「快速隧道换址」：App 卡片应显示离线/错误 → 编辑地址后重新验证成功。

## 3. 真机验收清单

| # | 项目 | 步骤 | 通过标准 |
|---|---|---|---|
| S1 | 启动与空态 | 打开 App；看首页 | 显示标题「设备」（与卡片左边距对齐，无左侧空白）、圆角设备卡片 + 底部摘要卡片、紧凑底部「设备/设置」标签；空态「还没有设备」与 FAB「+」；不崩溃 |
| S2 | 添加（手填） | 点 + → 输入地址/选「连接密钥」/粘贴密钥 → 验证并保存 | 返回列表并出现卡片（名称/主机名/在线）；重启 App 仍在；再次进入无需重输密钥（Cookie 预置） |
| S3 | 添加（扫码） | 在电脑控制台展示「手机扫码访问」二维码 → App 点 + → 扫码添加 → 对准 | 相机预览出现；识别后地址自动填入；保存成功；相机释放 |
| S4 | 动态密码模式 | 添加/编辑真实桥接 `设备 1`：选「连接密钥 + 动态密码」，输入密钥 + Authenticator 当前 6 位码 | 验证成功；错误动态码提示「动态码不正确或已过期」；只选「连接密钥」时提示切到双因素模式 |
| S5 | 仅动态密码（可选） | 在控制台为某测试密钥设「仅动态密码」→ App 选「仅动态密码」输入 6 位码 | 验证成功；无 key；Cookie 过期后（或控制台重新绑定后）提示重新验证 |
| S6 | 设备页与 Cookie | 点卡片进入真实桥接 | 全屏加载执行页（无额外原生标题栏，页面头部紧贴状态栏下方、输入框下方无多余空白；外层操作区与页面同底色，输入卡片为独立白色区块，底部两角大圆角、底部外边距与顶部一致）；验证过的设备直接进入，不再要求再登录一次；否则显示页面登录遮罩 |
| S7 | 返回键/全面屏手势（新版 `?shell=1`） | 在设备页内：打开任意弹窗 → 返回；打开会话详情 → 返回；在页面首页 → 返回（全面屏手势/返回键） | 返回先关弹窗 → 再回页内会话列表 → 首页返回到设备列表；列表页再按返回退到后台（不闪退） |
| S8 | 返回键（旧版 <0.3.80 执行服务降级） | 同上，但首页第一下返回 | 旧版页面首页第一下返回打开网页侧栏（预期降级），第二下回设备列表 |
| S9 | 文件选择 | 设备页附件面板点「照片/拍照/文件」 | 系统选择器弹出（Mygo Android 已实现 `onShowFileChooser`；实测点「照片」拉起 HyperOS 系统照片选择器）；选图/选文件后上传并显示在输入框附件区（已用真实 PNG/text File 验证上传与附件状态）；真实手选返回路径待人工确认 |
| S10 | 键盘/安全区 | 底部输入框、弹窗输入、TOTP 输入聚焦 | 键盘不遮挡输入框/弹窗按钮；顶部不被状态栏/刘海遮挡；无双重留白 |
| S11 | 麦克风/语音 | HTTPS 设备页打开语音输入（需页面设置开启麦克风按钮） | 首次弹出系统麦克风授权；授权后点击语音按钮进入「正在聆听」，再次点击停止后转写并填入输入框（需 `RECORD_AUDIO` + `MODIFY_AUDIO_SETTINGS`，已实测通过）；拒绝后页内提示不可用 |
| S12 | 下载 | 文件预览/附件点下载 | 保存到系统下载目录或给出明确行为（blob 支持以真机为准） |
| S13 | 多机与状态 | 添加真实 + 隔离两台；下拉刷新；看设置「刷新全部状态」 | 两台独立显示；状态在线；主机名分别正确；离线/需验证/限流文案正确 |
| S14 | 服务重启/令牌失效 | 重启隔离执行服务（或等真实桥接重启）后下拉刷新 | 自动换新 token，不要求重登；仍显示在线 |
| S15 | 密钥失效 | 编辑/轮换测试密钥或在控制台禁用后刷新 | 状态变「需验证」，提示重新输入密钥/动态码；编辑保存新凭据后恢复在线 |
| S16 | 删除与清凭据 | 左滑设备 → 删除；设置 → 清除全部已保存凭据 | 删除后卡片消失、凭据清除；清凭据后卡片变「需验证」；确认弹窗可用 |
| S17 | 编辑地址 | 左滑编辑 → 改地址/名称/认证方式 → 保存 | 保存后列表更新；换域名后旧 Cookie 失效需重新验证（符合预期） |
| S18 | 后台/前台 | 设备页按 Home 退后台再回来；切 Wi-Fi/飞行模式 | 回前台状态刷新正常；断网时卡片离线、恢复后自动/下拉恢复在线 |
| S23 | 侧栏返回设备列表入口 | 打开设备页（桥接 0.3.84+ 的新版页面，App 0.2.4+）→ 点击左上角菜单打开侧栏 | 设置（齿轮）按钮左侧显示「返回设备列表」图标按钮；真实点击后直接关闭设备页回到设备列表；旧版桥接页面 / 旧版 App 不显示该按钮，设置按钮仍靠右；系统返回逐层行为不变 |
| S24 | 实况通知 | 设置页开启「实况通知」（桥接 0.3.85+ 的 `active` 字段）；有任务运行中查看通知栏/锁屏 | 每台设备一条静默常驻通知：标题「设备 · N 个任务运行中 [· M 个等待处理]」、正文随状态（模型生成中 / 调用工具 / 等待客户端响应）与待处理交互更新；单任务点击直达会话、多任务打开设备页；任务全部结束自动关闭；关闭开关立即消失；未开保活退后台不更新、回前台恢复；Android 16 QPR1+ / ColorOS 16 可显示状态栏胶囊（API 36.0 模拟器无提升管线，预期无胶囊）；旧桥接静默并提示升级 |
| S25 | 默认设备探测 / 通知不重载 / 编辑保存 / 全屏扫码 | 冷启动默认设备在线与离线；通知跳转当前会话；编辑设备留空凭据改名称；编辑页点击「扫码添加」 | 在线直接进入远程控制页首页、离线停留设备列表；同会话通知不重新加载（页面标记保留）、其他会话正常切换；留空连接密钥仅改名称保存成功且仍在线；扫码进入独立全屏「扫码添加」页面，系统返回/取消扫码只关闭扫码页回编辑页，可重复打开 |
| S21 | 默认设备 | 编辑设备 → 打开「设为默认设备」→ 保存 → 强杀并重开 App | 列表卡片显示「默认」；重开 App 直接进入该设备页面；返回可回设备列表 |
| S22 | 应用图标 | 桌面查看 Cursor Bridge 图标 | 与执行页 Cursor 图标一致（黑底圆角方块 + 白色立方体光标） |
| S19 | 安全 | 抽查日志/界面/错误文案 | 不显示连接密钥/动态码/Cookie 明文；错误信息为中文提示 |
| S20 | 安装包 | `adb install` Release APK | 安装成功（arm64v8a，targetSdk 36，minSdk 26） |

## 4. 本机自动化辅助（可选）

- 检测设备：`adb devices`（USB 调试授权后出现 `device`）。
- 看日志：`adb logcat -s mygo Go AndroidRuntime chromium`。
- 截图：`adb exec-out screencap -p > shot.png`；导出 UI 树：`adb shell uiautomator dump /sdcard/ui.xml && adb pull /sdcard/ui.xml`。
- 重新构建：`go tool mygo build -platform android/arm64`（约 15 秒增量 / 首次约 3–6 分钟：macOS Apple Silicon 实测 3m18s，Windows 约 6 分钟）。

## 5. 已知限制（测试时不要误判为 Bug）

- Release 构建不启用自动化插件与 WebView 调试端口（无法 `adb forward webview_devtools_remote_*` 或使用 automation 驱动）；需要自动化验证时请装 debug 构建。
- 当前只做**前台**状态刷新与等待输入计数；**没有**后台通知/推送（Phase 2）。
- Android 构建只接受 `https://` 地址；`http://` 局域网地址会被拒绝（桌面开发构建才允许 http）。
- 壳层对同一 host 不同端口的设备共享 WebView Cookie（Cookie 不按端口隔离）；多机请用不同域名/IP（真实隧道域名与 localhost.run 域名天然不同）。
- 隔离服务的 localhost.run 隧道不稳定、延迟高，重连换域名后需更新 `executionRemoteUrl` 与 App 设备地址。
- 旧版执行服务（<0.3.80）无 `?shell=1`：首页第一下返回会开网页侧栏（见 S8）；本机已安装 0.3.80，具备完整壳模式。
- 写操作（发消息/停止/回答/删除会话）在隔离服务上会连到本机真实 Agent Host；未做专门隔离，测试时避免误操作真实会话。

## 6. v0.2.7 下载通道验收（2027-01-01）

- 设备页 `?shell=1` 页面内：导出会话长图 → 保存弹层「下载到手机」、导出会话 Markdown → 「下载到手机」、文件查看器下载按钮 → 文件写入公共 Downloads（`/sdcard/Download/<页面建议文件名>`，MediaStore `is_pending=0`）；页面 toast「已开始下载」+ 原生 Toast「已保存到下载：<文件名>」；同名文件自动编号（`name (1).ext`）。
- 依赖桥接 0.3.92+ 页面（CSP `connect-src 'self' blob:` 与 `window.__bridgeDownloadName`）；旧桥接页面文件名会回落为 `download`，CSP 未放开 blob: 时读取失败并提示「保存失败」。

## 7. 历史更新记录与长更新说明验收（2027-01-02）

- 模拟器直连 `api.github.com` 会被 RST；验收用宿主机本地 mock 服务（监听 `0.0.0.0:18080`），`CURSOR_BRIDGE_UPDATE_API` 经 debug 版 `mygo.env` 指向 `http://10.0.2.2:18080`（模拟器访问宿主机用 `10.0.2.2`）：
  - 启动：`adb shell am start -W -n com.cursorbridge.app/dev.mygo.MyGoActivity --es mygo.env 'CURSOR_BRIDGE_UPDATE_API=http://10.0.2.2:18080'`；
  - mock 路由：`GET /repos/kingchen95272025/cursor-bridge-app/releases/latest` 返回 `tag_name: v9.9.9` 与很长的 Markdown 正文（多段、列表、代码块、尾部标记）；`GET /repos/kingchen95272025/cursor-bridge-app/releases?per_page=10&page=<n>` 提供 ≥2 页（每页 10 条 + `Link: <...page=2>; rel="next"`），并可让某页首次返回 500 再成功以验证重试；
  - mock 脚本与运行日志放 `/tmp` 独立目录，验收结束关闭服务。
- 验收项：
  1. 设置页「更新」组出现「查看历史更新记录」；打开历史页：加载中 → 版本号 / 日期 / 标题 / 两行摘要列表 → 「加载更多」按钮与触底自动翻页 → 第 2 页追加去重 → 页脚「已显示全部 N 个版本」；失败页显示「加载失败：… 点击重试」并可重试成功；空结果时显示「暂无更新记录」。
  2. 点历史条目 → 完整说明阅读页（Markdown 标题/列表/代码块渲染，尾部文本可见）→ 「全屏」隐藏系统栏（截图对比）→「退出全屏」恢复 → 「在 GitHub 查看」→ 返回历史页 → 返回设置页。
  3. 设置页「检查更新」（mock latest v9.9.9 长正文）→「发现新版本 v9.9.9」→ 更新说明区可上下滚动且完整不截断 → 点「全屏」进完整阅读页可滚 → 退出/返回；也可用真实 API 观察「已是最新」（当前 0.2.7 为最新）。
  4. 稳定性：logcat 无 FATAL / ANR；App 数据与桥接真实数据不变；结束后 `adb emu kill` 关闭模拟器（数据保留）。
