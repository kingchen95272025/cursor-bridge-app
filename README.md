# cursor-bridge-app

Cursor Bridge 远程控制的 Android 客户端（Mygo 实现），一个 App 连接多台电脑上的桥接执行服务。

- **方案**：方案 A —— Mygo Go 原生壳 + WebView 直接加载各设备现有的远程控制网页（网页端保留；除已确认的页面 `?shell=1` 壳模式小改外，服务端零改动）。
- **应用**：`Cursor Bridge`（包名 `com.cursorbridge.app`），minSdk 26，发布仅 arm64-v8a，Release 仅支持 HTTPS 地址。
- **状态**：Phase 1 MVP 已实现并完成三轮真机反馈修改与 Release 构建（2026-12-31）；真机 E2E 记录见 [docs/design.md](docs/design.md) §15 与 [docs/testing.md](docs/testing.md)；**2026-12-31 完成模拟器验收与第二批增强**（见 [docs/design.md](docs/design.md) §17–§19）；**v0.2.3 已发布**（第四批：通知后台保活（应用内 `specialUse` 前台服务 + 设置页「后台保活」开关 + 电池优化引导）+ 底部标签栏美化（新线性 SVG 图标与胶囊激活态），§22）；**v0.2.4 已发布**（壳模式（`?shell=1`）侧栏头部设置按钮左侧新增「返回设备列表」入口，§23，需桥接 0.3.84+ 页面配合；Android 16 x86_64 模拟器验证通过）；v0.2.2（第三批：四类系统通知（任务完成 / 任务失败 / 工具授权 / 等待回答）+ 设置页通知类型管理 + 点击直达会话 + 设备列表拖动排序（§20，需桥接 0.3.83+ 的通知 feed 接口，旧版自动降级）+ 设备图标（平台默认徽标 macOS / Windows / Linux 与自定义图片上传，§21））；v0.2.1（设置页重设计、应用内检查更新/下载安装、TOTP 自动切换、等待输入通知等）。**v0.2.5 已发布**（实况通知（Android Live Updates，§24）：任务运行中每台设备一条静默常驻通知（标题/正文/chip 随实时状态与待处理更新、单任务点击直达会话、多任务打开设备页、任务结束自动关闭、关闭开关立即消失），需桥接 0.3.85+ 的通知 feed `active` 字段；开关默认关闭、轮询 5 秒；Android 16 请求状态栏胶囊，模拟器验收见 §24.4，真机胶囊待验证；方案与调研见桥接仓库 `docs/live-notifications-design.md`）。**v0.2.7 已发布**（WebView 原生下载通道（本地 Mygo 补丁，§26）：导出会话长图 / Markdown 与文件查看器下载在 App 内直接保存到手机公共 Downloads 并带上页面建议的文件名；需桥接 0.3.92+ 页面配合 CSP `connect-src blob:` 与 `window.__bridgeDownloadName`）。**v0.2.6 已发布**（默认设备冷启动实时探测：在线直接进入设备页首页、不在线停留设备列表；通知跳转同一会话（或设备页首页）时不重新加载页面；编辑设备只改名称/平台/图标/默认设备时本地直接保存（沿用已保存凭据，不再要求补填连接密钥/动态密码）；扫码改为独立全屏「扫码添加」页面，返回键/取消只关闭扫码页，§25）。**v0.2.8 已发布**（Bot 模式 4 类通知与开关（Bot 自动任务完成 / 失败 / 等待回答 / 等待工具授权，需桥接 0.3.96+ 配合 Bot 模式通知/页面能力）；冷启动默认设备沿用上次设备、前台/快照自动刷新探针（运行中不打断）、设置开关行整行点击；设置页「查看历史更新记录」分页加载与全屏阅读，检查更新发现新版本说明可滚动 + 全屏；修复 App 壳注入样式因旧缓存覆盖新部署 CSS 的问题）。**v0.2.9 已发布**（修复冷启动 / 刷新进入设备页 WebView 的闪屏与状态栏、底部黑条：页面底色在首帧前即同步到窗口背景、系统栏区域与 WebView 空页（跨启动记忆上次页面底色），页面未就绪时透明 body 不再被误读为纯黑，主题切换实时同步）。**v0.2.10 已发布**（WebView 全屏充满（状态栏/手势条后延伸到页面，尺寸恒定不再拉伸）；安全区由宿主注入（Android WebView 的 env() 恒为 0）：首屏（顶栏/侧栏头/输入区）首帧即按安全区布局、不再等样式注入后跳位；消除切页黑帧（SurfaceView 预设层级/透明格式不再重建）与系统深色下的初始深色画布闪现）。
- **发布**：[v0.2.10](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.10) —— 下载 `cursor-bridge-0.2.10.apk`（WebView 全屏充满、宿主注入安全区（首帧即正确布局）、切页黑帧与初始深色画布闪现修复；arm64-v8a，minSdk 26；当前 Release 使用 debug key 签名，正式分发前请改用自有 keystore）。历史版本：[v0.2.9](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.9)、[v0.2.8](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.8)、[v0.2.7](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.7)、[v0.2.6](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.6)、[v0.2.5](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.5)、[v0.2.4](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.4)、[v0.2.3](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.3)、[v0.2.2](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.2)、[v0.2.1](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.2.1)、[v0.1.0](https://github.com/kingchen95272025/cursor-bridge-app/releases/tag/v0.1.0)。
- **完成情况**：设计文档 §16 逐项标注 Phase 0/1/2/3 的完成状态与缺口。
- **方案文档**：[docs/design.md](docs/design.md)（实施记录见 §15，完成情况见 §16）
- **测试指南**：[docs/testing.md](docs/testing.md)
- **版本与发版**：[docs/release.md](docs/release.md)（版本号规则、`scripts/bump-version.sh` 自动递增、发版步骤）

## 关联仓库

- 服务端（执行服务 / 远程控制网页）：`../magpie-agent-cursor-bridge-enhanced`（`control/execution-server.js`，默认端口 3590）
- Mygo 框架：<https://github.com/egoist/mygo>

## 开发环境

### macOS（本机，2026-12-31 搭建）

- Go 1.27.4（`/usr/local/go`；go.mod 固定 1.27.5，`go` 命令经 GOTOOLCHAIN=auto 自动使用 go1.27.5 工具链）
- Mygo CLI 0.11.1（`go tool mygo`，go.mod 以 `tool` 固定）
- Android SDK（`/usr/local/share/android-commandlinetools`，Homebrew cask `android-commandlinetools`）：platform-tools 37.0.3、platforms/android-36、build-tools/36.0.0、ndk/29.0.14206865、emulator 37.3.10、system-images/android-36/google_apis/arm64-v8a
- JDK 21（`JAVA_HOME=/Library/Java/JavaVirtualMachines/jdk-21.jdk/Contents/Home`，满足 JDK 17+）
- 环境变量已写入 `~/.zshrc`（`ANDROID_HOME` / `ANDROID_SDK_ROOT` / `PATH` 含 platform-tools、emulator 与 cmdline-tools），新终端直接可用
- 模拟器 AVD：`cursor-bridge-api36`（API 36，arm64-v8a，验收用 headless 实例）；`cursor-bridge-api36-user`（同配置第二 AVD，供开窗口操作，可与前者并存）
- **Mygo 本地补丁**：依赖原版 v0.11.1 + `go.mod` 的 `replace github.com/egoist/mygo => ./third_party/mygo`（项目内模块副本）。含两处本地补丁：① 移植上游 **#4670**（commit `a434f550`，file chooser 回传同时读 `clipData`），修复「从系统照片/文件选择器真实手选返回后 `input.files` 为空、附件不上传」；② **WebView 下载通道**（0.2.7，`WebWindow.kt` `setDownloadListener`：blob/data 经页面读取写入公共 Downloads、http(s) 交 DownloadManager，见 design.md §26；上游 Android 端尚无下载实现，升级 Mygo 时需保留）。升级到含 #4670 的 Mygo 版本（v1.0.0-beta.16+，但 UI API 已重构需迁移）后删除 `third_party/mygo` 与 replace（届时需重新评估下载补丁）。

常用命令：

```sh
go test ./...
go tool mygo build -platform android/arm64          # -> build/android/cursor-bridge-0.1.0.apk / .aab
go tool mygo build -platform android/arm64 -debug -o build/android-debug   # 自动化测试用 debug 包
adb install -r build/android/cursor-bridge-0.1.0.apk
emulator -avd cursor-bridge-api36                    # 启动模拟器（headless 加 -no-window；或 USB 连接真机）
emulator -avd cursor-bridge-api36-user               # 带窗口的第二 AVD（与上者并存，需 adb -s 指定设备）
```

### Windows（原开发机，2026-12-31 补齐模拟器环境）

- Go 1.27.5（`D:\Tools\go`）
- Mygo CLI 0.11.1（`go install github.com/egoist/mygo/cmd/mygo@latest`，go.mod 以 `tool` 固定）
- Android SDK（`D:\Android\Sdk`）：platform-tools 37.0.3、platforms;android-36、build-tools;36.0.0、ndk;29.0.14206865、**emulator 37.3.10、system-images;android-36;google_apis;x86_64**
- JDK 17（`JAVA_HOME=C:\Program Files\Java\jdk-17`；`sdkmanager` / `avdmanager` 使用 JDK 21 亦可）
- 模拟器 AVD：`cursor-bridge-api36`（Pixel 7，API 36 / Android 16，**x86_64**，`hw.keyboard=yes`，headless 运行；创建命令：`avdmanager create avd -n cursor-bridge-api36 -k "system-images;android-36;google_apis;x86_64" -d pixel_7`）
- 本机模拟器注意事项（Windows + WHPX）：
  - 必须加 **`-gpu host`**（使用 Intel Iris Xe 硬件加速）；`-gpu swiftshader_indirect` / 默认 auto 会走 SwiftShader / lavapipe 的 LLVM JIT，应用渲染 WebView 时 qemu 会崩溃（exit 139）。
  - headless 冷启动后虚拟 WiFi 可能未自动连接（`wlan0` NO-CARRIER）：`adb shell svc wifi enable` 后 `adb shell cmd wifi connect-network AndroidWifi open`（`cmd wifi list-scan-results` 应看到 `AndroidWifi`），随后 `ping <设备域名>` 可解析。
  - 软件渲染下 System UI 偶发 ANR 弹窗会拦截输入：`adb shell settings put global hide_error_dialogs 1` 可隐藏。
  - 自动化 debug 构建：临时把 `mygo.json` 的 `android.abis` 加 `"amd64"` 后 `go tool mygo build -platform android/amd64 -debug -o build/android-debug`（Release 后改回 `["arm64"]`）；启动 `adb shell am start -n com.cursorbridge.app/dev.mygo.MyGoActivity --es mygo.env 'MYGO_AUTOMATION=@app'` + `adb forward tcp:9000 localabstract:app`；CLI 在 `third_party/mygo` 目录 `go build -o ../../test/tmp/mygo-automation.exe ./plugins/automation/cmd/mygo-automation`。WebView CDP：`adb forward tcp:9333 localabstract:webview_devtools_remote_<pid>`。

常用命令：

```sh
export PATH="/d/Tools/bin:/d/Tools/go/bin:/d/Android/Sdk/platform-tools:/d/Android/Sdk/emulator:$PATH"
export GOPATH='D:\Tools\gopath' ANDROID_HOME='D:\Android\Sdk' ANDROID_SDK_ROOT='D:\Android\Sdk' JAVA_HOME='C:\Program Files\Java\jdk-17'
go test ./...
go tool mygo build -platform android/arm64   # -> build/android/cursor-bridge-0.2.6.apk / .aab
adb install -r build/android/cursor-bridge-0.2.6.apk
emulator -avd cursor-bridge-api36 -no-window -no-audio -no-boot-anim -no-snapshot -gpu host
```

## 已实现（Phase 1 MVP）

- **设备管理**：设备列表（左侧设备图标、在线/需验证/限流/离线、运行中/等待输入数、下拉刷新、左滑编辑/删除、空态、提示条）、**设备图标**（新建/编辑选择设备平台类型 macOS / Windows / Linux 自动带出美观的默认徽标；支持「选择图片」自定义上传，居中裁方存 `logos/<设备ID>.png`，可「恢复默认」；旧设备显示中性徽标）、**拖动排序**（≥2 台设备时标题行「排序」→ 按住卡片上下拖动调整顺序，松手自动保存到 `machines.json`）、添加/编辑（HTTPS-only on Android、`/healthz` + 登录 + `Overview` 验证、连接密钥/仅动态密码/密钥+动态密码三种模式、二维码扫码 `plugins/camera`（独立全屏「扫码添加」页面）、旧 `#k=` 链接兼容；编辑时只改名称/平台/图标/默认设备且未填新凭据 → 本地直接保存，沿用已保存的密钥 / Cookie / 认证方式，不要求补填）、删除确认、清除全部凭据。
- **设备页**：根窗口内全屏嵌入式 WebView 加载 `base_url/?shell=1`（无额外原生标题栏）；PreloadScript 预置会话 Cookie（免二次登录）并中和页面重复的 `env(safe-area-inset-*)` 留白，同时注入覆盖 CSS：外层操作区与页面同底色，输入卡片（模式/模型栏 + 输入行）为独立白色圆角卡片，底部两角大圆角贴合手机屏幕圆角、底部外边距与顶部一致；向页面注入 `window.__bridgeShellOpenDeviceList()` 钩子（0.2.4，侧栏「返回设备列表」入口调用，`OnWillNavigate` 截获同源哨兵路径后关闭设备页回列表）；权限仅对本机 origin 放行麦克风/相机；下载经本地补丁落盘公共 Downloads（0.2.7，§26）；导航限制本机 origin；拒绝 `window.open`。
- **语音与附件**：WebView 语音输入可用（声明 `MODIFY_AUDIO_SETTINGS` + `RECORD_AUDIO`，实测录音→停止→转写填入输入框）；附件面板支持照片/拍照/文件（Mygo `onShowFileChooser` 拉起系统选择器；页面压缩后上传，实测图片/文件上传与附件状态渲染正常）。
- **返回行为**：`OverlayShortcut(KeyBack/Escape)` → 页面 `__bridgeShellBack()` 处理弹窗/抽屉/详情，首页则由壳层回设备列表（配合网页 `?shell=1`；旧版页面按 history 状态降级）；壳模式侧栏头部（设置按钮左侧）另有「返回设备列表」入口（0.2.4，需桥接 0.3.84+ 的页面；旧版页面不显示该按钮）。
- **默认设备**：编辑设备里可设「设为默认设备」，列表显示「默认」标记；打开 App 时实时探测默认设备是否在线——在线直接进入其远程控制页首页，不在线（或探测超时 6 秒）停留在设备列表（首台添加的设备自动设为默认）。
- **外观**：圆角设备卡片 + 底部摘要卡片（共 N 台设备 / N 在线）、紧凑底部标签栏（新线性 SVG 图标：设备=显示器+手机、设置=齿轮；激活项 30dp 圆角胶囊 + 12sp/600 文字，§22.2）、圆形添加按钮、Cursor 图标作为应用图标；添加/编辑设备页为分区卡片样式（设备信息 / 认证 / 启动 + 全宽按钮）；状态栏/导航栏/底部操作条与执行页背景色一致（浅色 `#F5F5F5` / 深色 `#101217`），全面屏沉浸显示。
- **设置页与应用内更新**：Hero 卡（应用图标 / 名称 / 版本 pill）+ 分组圆角卡片（设备：刷新全部状态、清除全部凭据；通知：任务完成 / 任务失败 / 工具授权 / 等待回答四类开关、后台保活开关与「允许后台运行」入口（§22.1）与发送测试通知；更新：检查更新、查看历史更新记录、下载安装；关于）。检查更新读 GitHub Releases（`kingchen95272025/cursor-bridge-app` 的 `releases/latest`），比较版本后展示新版本与**完整更新说明**（Markdown 渲染在限高可滚动区，不再截断；「全屏」进入独立阅读页，可切换全屏隐藏系统栏并在 GitHub 查看），下载 APK 到缓存并经系统安装器安装（声明 `REQUEST_INSTALL_PACKAGES`；未授权时跳系统「安装未知应用」设置页，返回后再点安装）；「查看历史更新记录」分页拉取 Releases 列表（`per_page=10`、过滤 draft / prerelease、按版本号降序去重、触底或「加载更多」翻页、失败重试、内存缓存），点版本进入完整说明阅读页（§19.4）；`CURSOR_BRIDGE_UPDATE_API` 可改 API 根（测试用）。页面内容下载仍受 Android 平台限制（§18.4）。
- **系统通知（四类，默认仅 App 前台运行时生效）**：轮询设备执行服务的通知 feed（8 秒，回前台立即补拉），按设置页开关发出系统通知——任务完成 / 任务失败（一次性事件，按事件 id 去重）、工具授权（审批）与等待回答（问答，按「设备 + 类型 + 会话」聚合，处理完自动关闭）；点击通知直达对应会话（`?shell=1&conversation=<id>`，同设备复用 WebView 导航，冷启动同样生效；目标就是当前页面的会话——或首页目标且当前已在首页——时不重新加载页面）；退后台不轮询、回前台补发期间完成的任务；通知偏好存 `notifications.json`（默认全开）；网页 / 浏览器环境不接入系统通知。需桥接 **0.3.83+**，旧版 404 时静默降级为无通知。**后台保活（0.2.3，§22.1）**：设置页「通知」新增「后台保活」开关（默认关闭），开启后由 Android 前台服务（`specialUse`）保持后台轮询并显示常驻静默通知，可引导忽略电池优化；关闭则回退前台实时 + 回前台补发。
- **状态监控**：启动/回前台/15s 定时/手动刷新，并发 4、ETag、429 退避、错误分类与中文提示；设备行「等待输入」由通知 feed 的 pending 不同会话数统计（全量活跃会话）。
- **安全**：连接密钥/Cookie 存系统安全存储（Android Keystore）；密码/密钥不写日志；错误信息脱敏。
- **测试**：`bridgeclient` / `profiles` / `app` 单元测试 + 无头 UI 测试；真实桥接与隔离执行服务（HTTPS 隧道）协议探测通过。

## 尚未完成（后续阶段）

- 模拟器验收已覆盖（2026-12-31，见 [docs/design.md](docs/design.md) §17、§18）：真实手选照片/文件返回上传（含 Mygo #4670 本地补丁）、全面屏手势返回、真实 TOTP / key+totp / 恢复码登录、服务重启自动换 token、密钥禁用提示、隧道换址重验证、多机 5 台并行、删除设备；第二批：`totp_required` 表单自动切换、等待输入系统通知（点击进入设备 / 设置页测试通知）、性能实测（冷启 1.8s、PSS ≈128 MB）；第三批（§20）：四类系统通知（审批 / 问答 / 完成 / 失败）与文案、处理完自动关闭、点击与冷启动直达会话、退后台不提醒与回前台补发、设置页开关即时生效与持久化、拖动排序持久化；设备图标（§21）：平台默认徽标切换与持久化、系统 Photo Picker 自定义上传与落盘、「恢复默认」删除图标文件、排序模式图标显示；第四批（§22，0.2.3）：后台保活开关（前台服务 `specialUse`、常驻静默通知、退后台完成任务仍提醒、关闭后回前台补发、强杀重启恢复、电池优化弹窗与状态刷新）与底部标签栏新图标/胶囊样式截图验收。
- 仍未验证：二维码识别回调（模拟器无真实摄像头画面；全屏扫码页面、权限流程、返回/取消/重开已在模拟器验证）、写操作（发消息/停止/回答，避免触碰真实 Agent Host）。
- 后台通知：应用内前台服务（`specialUse`）保活与「后台保活」开关已实现（0.2.3，§22.1）；FCM 推送未做；SSE 客户端（当前 Overview + Live 轮询）。
- 下载保存：已由 **0.2.7** 本地补丁支持（`WebWindow.kt` `setDownloadListener`，见 §26 与 §18.4 后续）；http(s) 下载交系统 DownloadManager（通知栏可见），blob/data 由页面读出写公共 Downloads。
- 可选服务端改动 `host.instanceId`；`?shell=1` 与 `__bridgeShellBack` 已随桥接层 **v0.3.80** 发布（`?shell=1` 见 `daf1a9c`，`__bridgeShellBack` 见 `0301b97`）；release keystore 签名与 `mygo publish` 未配置（当前 Release 构建使用 debug key）。
