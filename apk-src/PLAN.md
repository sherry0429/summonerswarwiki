# Android APK 开发计划：悬浮取点识图 → 魔灵标签

> 状态：已实现，并通过 Android 15（API 35）模拟器烟测（2026-12-30 更新）。
> 源码目录：`apk-src/`；发布产物目录：仓库根目录 `dist/`。
> 需求来源：悬浮球取点 → 识别点击处卡片边框 → 截图 → 调本项目图片搜索 API → 在边框上方展示标签 10 秒（时长可在 APP 内配置）。

## 1. 目标与交付物

**目标**：做出一款 Android 工具 APP。用户完成授权后，屏幕上常驻一个黑底、橘色按钮的悬浮球；点悬浮球后在目标卡片上点一下，APP 定位该卡片边框、截取卡片图像、调用本项目 `POST /api/search`，把返回的标签统一显示在卡片上方，默认 10 秒后消失，显示时长可在 APP 内设置。

**交付物**：

- `apk-src/` 下的完整 Android 工程（Kotlin，Gradle，可复现构建）。
- `dist/` 下的可安装 APK 与校验文件，如 `dist/sw-helper-0.1.0-debug.apk`、`dist/sw-helper-0.1.0-debug.apk.sha256`。
- 安装/授权/配置说明（`apk-src/README.md`）、测试记录、发布说明。
- 不修改 Go 服务端代码；只消费现有 API。若服务端需配合（例如新错误码），单独记录，不并入本任务。

## 2. 需求拆解与关键交互

### 2.1 用户流程

1. 启动 APP，进入授权引导。
2. 授予所需权限：悬浮窗、通知（Android 13+）、屏幕捕获（MediaProjection，每次会话都要同意）、网络；按需引导关闭电池优化。
3. 启动悬浮球：前台服务运行，屏幕上出现黑底、橘色按钮的球窗，可拖动，重启后保留位置。
4. 取图：点悬浮球进入“取点”态；在屏幕任意位置点一下，记录触点，定位触点所在卡片的边框。**一次取点只处理一次点击。**
5. 截图并请求 API；返回 `monster.tags[].label` 后，在卡片边框正上方统一展示所有标签，默认 10 秒（可配置），期间不拦截触摸。
6. 再次点球可继续下一次取图；关闭服务或退出 APP 后球消失。

### 2.2 两个必须先定下来的交互假设

**A1（已确认）**：悬浮球本身收不到球外触摸，所以不能“球在屏幕上就一直监听所有点击”。按确认结果，交互为**点球进入取点态，再点目标卡片**；取点态只接受一次触摸，**取点这一下被 APP 消费，不再传给下层游戏**。为防误操作，取点层有超时自动退出、滑动距离超过阈值则取消、再次点球可取消。无障碍手势重放不在本期范围。

**A2（已确认）**：本项目的图片匹配是按**整张游戏头像格**设计的：`IMAGE_MATCHING.md` 说明游戏内头像格包含金色边框、顶部星级、等级和元素徽章，服务端 `detect_monster_tile()` 依赖星带和金色边框，命中后还会先按元素徽章限定属性再匹配。按确认结果，**裁剪到卡片外框边界并保留边框和星带整格发送**，标签仍显示在边框上方。不再提供“只发边框内画面”的默认切换。

**A3（已确认）**：按需求“标签统一展示”，浮层只显示标签（如“破甲辅助”），不展示魔灵名、候选列表或图片；魔灵名只用于日志和设置页调试。没有标签或 `matched=false` 时，在同一位置显示简短的“暂无标签”/“未识别到魔灵”，避免用户以为没反应。

**A4（已确认）**：最低 Android 8.0（API 26）；compileSdk/targetSdk 35。**A5（已确认）**：API token 由用户在设置页手动填写。

### 2.3 运行状态机

```text
IDLE ──点球──▶ ARMED ──单点──▶ CAPTURING ──▶ DETECTING ──▶ REQUESTING ──▶ SHOWING ──N秒──▶ IDLE
  ▲             │超时/滑动/再点球        │无候选          │失败             │失败
  └─────────────┴────────────────────────┴────────────────┴────────────────┴──▶ IDLE
```

- `ARMED`：只存在一个全屏透明取点层，不显示变暗遮罩；托盘球变为橘色描边的“待取点”态。
- `CAPTURING`：先隐藏球和旧标签窗（它们也会被 MediaProjection 截进去），等待 1–2 帧后抓一帧，然后恢复球。
- `SHOWING`：标签窗 `FLAG_NOT_TOUCHABLE`，不抢焦点；新取图立即关掉旧标签；服务停止时清理所有窗口。
- 同一时刻只允许一个请求；新的取点/请求会取消上一个未完成请求（协程取消 + 递增 generation 防串台）。

## 3. 技术方案

### 3.1 技术选型

| 项 | 选择 | 理由 |
|---|---|---|
| 语言/UI | Kotlin + Android Views/XML | 浮窗、WindowManager、Service 用传统 View 更直接，APK 体积更小，避免 Compose 在 overlay 中的额外依赖 |
| minSdk / targetSdk | minSdk 26（Android 8.0）/ targetSdk 35 | `TYPE_APPLICATION_OVERLAY` 从 26 开始；覆盖主流设备。target 35 满足当前商店要求，需按届时最新规则调整 |
| 包名 | `top.poecurrency.swhelper`（暂定） | 与项目域名一致 |
| 网络 | OkHttp + kotlinx.serialization | 轻量、可取消、超时可控 |
| 图像检测 | 纯 Kotlin 位图检测（边缘/轮廓/方框评分）；准确率不足时再评估引入 OpenCV Android | 避免为单一功能引入数十 MB 原生库；检测器接口隔离，便于替换 |
| 配置存储 | SharedPreferences/DataStore；token 存 EncryptedSharedPreferences | 时长、URL 普通存储；token 加密存储 |
| 构建 | Gradle + Android Gradle Plugin；JDK 17；compileSdk 35 | 标准工具链 |
| 最低依赖 | `androidx.core-ktx`、`appcompat`、`material`、`lifecycle-runtime-ktx`、`coroutines-android`、OkHttp、kotlinx-serialization | 不引入图片加载库，避免额外权限 |

### 3.2 模块与文件规划

```text
apk-src/
  PLAN.md                             # 本计划
  README.md                           # 后续：构建、安装、授权、API 配置说明
  settings.gradle.kts
  build.gradle.kts
  gradle.properties
  gradlew / gradlew.bat / gradle/wrapper/
  app/
    build.gradle.kts
    src/main/AndroidManifest.xml
    src/main/java/top/poecurrency/swhelper/
      MainActivity.kt                 # 授权引导、状态、启动/停止
      SettingsActivity.kt             # URL、token、显示时长（1–60 秒）
      permission/PermissionGuide.kt
      service/FloatingBallService.kt  # 前台服务、生命周期、通知
      overlay/BallWindow.kt           # 黑底橘色球窗，拖动/点击/状态
      overlay/TapCaptureOverlay.kt    # 全屏透明、单点取点、超时/滑动取消
      overlay/TagResultWindow.kt      # 卡片上方标签窗、定时关闭
      capture/ScreenCaptureController.kt  # MediaProjection/VirtualDisplay/ImageReader
      capture/ScreenFrame.kt          # 位图 + 屏幕坐标 + 旋转处理
      vision/CardFrameDetector.kt     # 边框定位（接口 + 纯 Kotlin 实现）
      vision/CardCandidate.kt
      network/SearchApi.kt            # POST /api/search、认证、错误映射
      network/SearchModels.kt
      data/SettingsStore.kt
      util/DisplayMetrics.kt
    src/main/res/...
    src/test/                         # JVM 单测（检测器、JSON、设置校验）
    src/androidTest/                  # 可选：窗口/权限相关仪器测试
scripts/build-apk.sh                  # 构建并复制到 dist/，生成 sha256
dist/                                 # 构建产物，不提交 APK
```

### 3.3 悬浮球与取点

- 球窗：`TYPE_APPLICATION_OVERLAY`、`FLAG_NOT_FOCUSABLE`、`FORMAT_TRANSLUCENT`，黑色圆形背景 + 橘色图标/按钮；大小约 56dp，可拖动并吸边，位置持久化。球本身不弹权限对话框。
- 权限：`SYSTEM_ALERT_WINDOW`。启动前检查 `Settings.canDrawOverlays`；运行中被系统收回权限时停止取点并提示。
- 取点层：`TYPE_APPLICATION_OVERLAY` 全屏透明 View，只有 `ACTION_DOWN`/`ACTION_UP` 且移动小于 touch slop、时长小于约 300ms 才视为有效点；用 `MotionEvent.rawX/rawY` 作为屏幕坐标。默认 5 秒无人点击自动撤销取点态，避免挡住下层。
- 不抢焦点：`FLAG_NOT_FOCUSABLE`，返回键仍交给下层。标签窗与取点层都不设背景 dim。
- 取点层自己会盖住球；若用户此时点到球所在区域，按取消处理。
- 诊断：调试模式可把取点坐标和检测框画在缓存图片里，便于真机调参；正式版不写相册（无需存储权限）。

### 3.4 屏幕捕获

- 授权：用 `MediaProjectionManager.createScreenCaptureIntent()`，必须在 Activity 中拿到授权结果；Android 14+ **每次会话都必须重新授权**，不能复用上次 result。把 result 传给前台服务启动。
- 前台服务：`FloatingBallService`，通知渠道 + 常驻通知（含“停止”动作）。manifest 中声明 `FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_MEDIA_PROJECTION`、`POST_NOTIFICATIONS`；开始 `createVirtualDisplay` 前先 `startForeground(..., FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION)`。
- 捕获：`ImageReader`（`RGBA_8888`，最大屏幕尺寸）→ `acquireLatestImage()` 取一帧，处理 rowStride/pixelStride 后生成 `Bitmap`。授权回调、`MediaProjection.Callback` 的停止/尺寸变化要处理；Android 14+ 必须先 `registerCallback` 再创建虚拟屏幕。
- 旋转/折叠屏：监听显示尺寸与旋转变化，**调用现有 VirtualDisplay 的 `resize()` 并更换 ImageReader surface**（不重建 VirtualDisplay，targetSdk 34+ 每个投屏 token 只能支持一次录制）；坐标统一用“截图位图像素”，由 `DisplayMetrics` 换算，不假设竖屏。
- 只保留一帧内存截图，用完立即 recycle；避免 ImageReader 积压导致卡顿。取图超时（约 800ms）视为失败并提示。
- 截图会包含本 APP 的悬浮球和标签窗，所以抓帧前隐藏它们；全屏透明取点层不影响像素。若下层页面带 `FLAG_SECURE`，该区域会变黑，属于系统限制，需在真机上确认游戏页面不触发。
- 隐私：**只上传裁剪后的卡片图**（约几百像素，PNG/JPEG，最长边限制在 512px 左右，超限先缩放），不传整屏；请求带 token。

### 3.5 边框定位与裁剪（核心风险）

输入：整屏 `Bitmap` + 触点 `(x, y)`。输出：触点所在卡片的外框矩形，或“无候选”。

1. 以触点为中心取 ROI（默认半径约 320dp，可在调试配置里调），先下采样到长边约 960px 做检测。
2. 用灰度 → 边缘检测（Sobel/Canny，纯 Kotlin 实现）→ 形态学闭运算/连通域 → 轮廓外接矩形；过滤条件：矩形必须包含触点、近似正方形（宽高比约 0.80–1.25）、边长在屏幕尺度合理范围（约 48–400dp，按屏幕密度换算）、接近屏幕内。
3. 对候选打分：外框四条边的边缘强度与厚度一致性、圆角/金色边框的低方差特征、顶部是否出现品红色星带、包含触点的位置合理性。取最高分；同时扩展顶部星带，得到完整卡片框（见 A2）。
4. 无可用轮廓时，回退为多尺度方框扫描（在触点周围对若干边长和偏移枚举，按边框边缘得分选最优）；仍无结果则用固定尺寸中心裁剪作最后兜底。
5. 裁剪：按外框从原分辨率截图裁剪，保留边框整格；若确认为严格内剪模式，则向内缩进边框宽度后输出。
6. 检测器返回 `candidate + confidence`；置信度低或 API 返回 `matched=false` 时，按候选分数依次换 1–2 个替代裁剪（例如不同尺度/偏移）重试，最多 2 次，仍失败则显示“未识别到魔灵”。不盲目把最高分候选当成功。
7. 测试：用游戏 RTA 选人/背包等截图做固定样例，记录期望框（IoU、是否包含触点）；先做检测器离线调参，再上真机。

不在前端计算魔灵标签、不调用名称搜索；识别完全以图片 API 的 `matched`/`verified` 为准。

### 3.6 API 对接

- 端点：`POST {baseUrl}/api/search`，`baseUrl` 默认 `https://summonerswarwiki.top:8443/swapii`，可在设置里改；需兼容末尾斜杠。
- 请求头：`X-Auth-Token: <token>`（也支持 Bearer，但统一用前者）；`Content-Type: application/json`。
- 请求体（示例）：
  ```json
  {
    "image_base64": "data:image/png;base64,iVBORw0KGgo...",
    "embed_images": "none",
    "top_k": 8
  }
  ```
  只拿标签，不下载图片。接口要求 token，设置页必须有 token 输入与“测试连接”。
- 响应消费：只用 `matched`、`verified`、`monster.tags[].label`；`matched=false` 时显示未识别。记录 `elapsed_ms`、`notes` 用于调试，不把 `confidence` 当概率。若命中同图标分组（`notes`/`same_icon`），先展示主候选标签并在调试日志标记，后续再考虑展示候选名。
- 超时：连接 3s、读取 12s、调用总超时 20s；使用协程 + OkHttp `Call.cancel()`，新请求取消旧请求。网络错误/5xx 仅重试一次（300ms 退避）；4xx 不重试。
- 错误映射：401/403 → “Token 无效或已过期”；400/413 → “图片处理失败，请重试”（裁剪图最长边 512px，远低于接口限制，不重发）；超时/无网 → “网络错误，请重试”；其余 → 简短错误提示。错误同样只显示在卡片上方的浮窗里，不弹系统对话框。
- 安全检查：token 放 `EncryptedSharedPreferences`，不打日志；默认走 HTTPS；调试构建允许局域网 HTTP（network security config 仅 debug）；不校验证书固定（避免运维换证书导致 APP 失效）。

### 3.7 标签浮层

- 独立 `WindowManager` 窗口（`TYPE_APPLICATION_OVERLAY`，`FLAG_NOT_FOCUSABLE | FLAG_NOT_TOUCHABLE | FLAG_LAYOUT_NO_LIMITS`），`FORMAT_TRANSLUCENT`，不抢焦点、不拦截触摸、不加 dim。
- 位置：卡片框正上方居中；用浮层实测高度计算 `y = cardTop - gap - height`，水平夹紧到屏幕安全区（避开刘海/状态栏）。屏幕顶部放不下时优先上移夹紧，仍被裁切时放到卡片下方作为降级；记录该降级日志。
- 内容：所有标签在同一个浮窗内逐行统一展示，自动换行；不显示魔灵名。窗口宽度限制在屏幕宽度约 86% 且不超过 360dp；标签很多时窗口继续向下延伸，不做“+N”折叠。浮窗只覆盖标签本身，窗口 alpha 设为 0.8 并配 `FLAG_NOT_TOUCHABLE`，避免挡住其余屏幕。
- 显示时长：默认 10s；设置项 1–60 秒（步进 1 秒），持久化并在下次显示时生效；使用 `Handler.postDelayed` 精确关闭，并在新取图/服务停止/旋转时立即移除。浮层生命周期只由主线程管理。
- 无障碍：浮层不是纯装饰时可加 `contentDescription`；不要求 TalkBack 支持为 MVP 阻塞项。

### 3.8 设置与权限页

- 首页：权限状态清单（已授予/去授权）、启动/停止按钮、当前 URI/token 状态、简短操作说明。启动前逐项校验。
- 设置页：
  - API 地址（默认值预填，保存前校验 URL）。
  - Token（普通文本输入、测试连接；不用密码输入框是因为 Android 14+ 会把含密码字段的整窗从屏幕共享中隐藏，使悬浮球运行时设置页变黑；保存时仍加密存储。测试用 `GET /api/search?name=Bastet&embed_images=none` 或一个固定名称，不打印 token）。
  - 标签显示时长：默认 10 秒，范围 1–60 秒，校验非法输入。
  - 可选：自动取消取点时间（默认 5 秒）、调试模式（保存检测框截图）。
- 授权引导：悬浮窗 → 通知 → MediaProjection（每次启动时在 Activity 里发起）→ 可选电池优化白名单。说明每种权限的用途；拒绝后按钮禁用并显示原因。Android 14+ 的 MediaProjection 授权弹窗需在 Activity 前台展示，服务不能静默续期。
- 运行时检查：权限被收回、投屏被系统状态栏停止、网络与 token 失效都给出可见错误，并让球回到可重试状态。

### 3.9 异常与边界清单

- 点空白处/非魔灵画面 → 检测失败或 `matched=false` → “未识别到魔灵”。
- 卡片在屏幕边缘被裁切 → 裁剪夹紧屏幕，尽量仍能识别；失败则提示。
- 连点、请求未返回时再点 → 取消旧请求，只保留最后一次结果。
- 旋转、分屏、折叠屏 → 检测坐标系失效时停止取点并提示重新操作。
- 服务被系统杀死 → 前台服务通知可重启；MediaProjection 需要重新授权。
- 下层 app 是 `FLAG_SECURE` → 截图黑屏，提示该页面不支持截图。
- 悬浮窗前被“勿扰/专注模式”或其它悬浮窗遮挡 → 仅记录日志，不强行处理。

## 4. 目录、构建与产物规范

- 源码全部放 `apk-src/`；**不要**提交 `app/build/`、`.gradle/`、`local.properties`。
- 产物统一由 `scripts/build-apk.sh` 生成到仓库根目录 `dist/`：
  - `dist/sw-helper-<version>-<variant>.apk`
  - `dist/sw-helper-<version>-<variant>.apk.sha256`
  - `dist/RELEASE_NOTES-<version>.md`（手工或脚本生成）
- 脚本行为：检查 JDK/Android SDK → `./gradlew --no-daemon clean assemble<Debug|Release>` → 从 `app/build/outputs/apk/...` 复制 → 生成 sha256 → 打印路径。支持 `--variant debug|release`、`--version`（默认取自 Git tag，回退 `0.1.0-dev`），不把签名密钥写进仓库。
- 签名：debug 用默认调试密钥；release 从环境变量读取 keystore/token（`ANDROID_KEYSTORE_PATH`、`ANDROID_KEYSTORE_PASSWORD`、`ANDROID_KEY_ALIAS`、`ANDROID_KEY_PASSWORD`），CI 用 secrets 注入。首次发布前生成并备份 keystore。
- `.gitignore`：忽略 `apk-src/.gradle/`、`apk-src/**/build/`、`apk-src/local.properties`、`dist/*.apk`；保留 `dist/README.md`（产物命名说明）和校验文件/发布说明（可选提交）。
- CI（可选但建议）：`.github/workflows/android.yml`，tag 触发或在 PR 上构建 debug，产物上传为 workflow artifact；release 用 secrets 签名。当前 `.github/workflows/pages.yml` 不受影响。
- 版本：`versionName` 0.1.0 起步，`versionCode` 单调递增；在 `apk-src/README.md` 记录。

## 5. 里程碑与验收

工作量按 1 人估算，含自测，不含真机矩阵等待时间。

| 里程碑 | 内容 | 验收标准 | 估算 |
|---|---|---|---:|
| M0 环境与脚手架 | 安装 JDK 17/Android SDK；创建 Gradle 工程；接入最小启动页；`scripts/build-apk.sh` 可产出 debug APK 到 `dist/` | `dist/*.apk` 可安装、能启动；构建脚本一条命令成功 | 0.5 天 |
| M1 权限与服务 | 授权引导、前台服务、通知、黑底橘色球窗、拖动/吸边/持久化、停止 | Android 8–15 真机/模拟器上球能常驻、可拖动、不拦截下层普通触摸 | 1 天 |
| M2 取点与截屏 | 取点层、坐标、MediaProjection/VirtualDisplay/ImageReader、隐藏自身浮窗、旋转处理 | 任意一点取到正确帧；不出现旧帧/黑帧；连续取图无崩溃 | 1.5 天 |
| M3 边框定位 | 检测器 + 候选评分 + 回退裁剪 + 调试标注 + 离线样例测试 | 固定样例集 IoU/包含触点达标；空白处不误返回卡片 | 2 天 |
| M4 API 与标签浮层 | API 客户端、token、错误映射、标签排布、默认 10s、配置持久化 | 成功场景标签显示在目标上方并按时消失；把时长改成 3s/30s 立即生效；401/离线有提示 | 1.5 天 |
| M5 真机加固 | 多机型/系统版本、快速连点、旋转、权限被收回、投屏停止、性能与内存 | 通过第 6 节验收清单；无 Crash/ANR；无窗口泄漏 | 1.5 天 |
| M6 发布 | 签名、构建脚本、说明文档、发布说明、CI（可选） | 干净的 release APK 安装成功；`dist/` 有 APK+校验；tag 可复现构建 | 0.5 天 |

- 总估算约 8.5 人日；M3 检测准确率是最大不确定项，预留额外 1–2 天缓冲。若 M3 的纯 Kotlin 方案达不到准确率，评估切换到 OpenCV Android 的成本（APK 体积、ABI 裁剪）。
- 每个里程碑结束都产出一个可安装的 debug APK 到 `dist/`，方便中途真机验收。
- 完成定义（DoD）：① 授权 → 球 → 取点 → 截图 → API → 标签 → 自动消失全链路在至少 2 台真机跑通；② 默认 10s 可配置；③ 源码/构建/产物位置符合第 4 节；④ 本计划的测试清单通过；⑤ 文档写明已知限制和权限用途。

## 6. 测试计划

### 6.1 自动测试

- 单元测试：检测器在固定屏幕截图样例上的框定位（含空白页、单卡、多卡相邻、边缘裁切）；坐标换算；API 响应解析（成功/`matched=false`/notes/畸形 JSON）；401/413/超时映射；设置项范围与持久化。
- 模拟服务：用 MockWebServer 验证请求头、请求体字段、超时、取消行为；确认请求里只有裁剪图、不带整屏。
- 仪器测试（可选）：窗口 flags 与尺寸；权限判断的纯逻辑抽离后做 JVM 测试。

### 6.2 手工验收清单

- 系统/ROM：Android 8/10/11/13/14/15；至少一台国产 ROM（HyperOS/MIUI、ColorOS、OriginOS、One UI 中任一）和一台接近原生/模拟器；竖屏和横屏。
- 授权：首次逐项授权；拒绝/永久拒绝/从设置撤销；Android 14+ 每次重新授权；关闭电池优化/不关闭两种情况。
- 游戏内：RTA 选人卡片、背包/图鉴卡片、相邻多卡、点击在头像/星级/等级/徽章/边框上、卡片靠屏幕边缘、空白处。
- API：正常标签、无标签、同图标分组、token 过期、网络断开、慢响应、服务端 5xx、图片过大/格式错误。
- 浮层：标签位置在卡片上方且不挡操作；标签数量多时自动换行；切换时长（1/3/10/30/60 秒）；显示中再次取图；旋转/退出服务时清理；通知栏停止。
- 稳定性：连续 30 次取图；请求中连点；请求中旋转；切后台再回来；服务被系统杀死后重启；内存不持续增长。

### 6.3 验收指标（建议）

- 检测：内部样例集正确裁框率 ≥ 95%（IoU ≥ 0.90 且包含触点）；非魔灵区域不误报为“已识别”。
- 识别：成功取图到标签出现 p95 ≤ 2.5 秒（局域网/正常公网测试单独记录）；`matched && verified` 是唯一的自动接受条件。
- 展示：标签可见时长与配置值偏差 ≤ 0.2 秒（不计渲染延迟）；默认值 10 秒。
- 稳定性：上述清单无 Crash/ANR，无窗口泄漏，连续 30 次取图内存不持续增长。
- 隐私：抓包确认只有裁剪图上传，token 只在请求头，日志无 token。

## 7. 风险、依赖与待确认事项

| 风险/事项 | 影响 | 应对 |
|---|---|---|
| 边框检测在不同界面/分辨率下不稳定 | 高：直接决定识别成功率 | 先建真机截图样例集；多信号评分；候选重试；必要时 OpenCV；保留固定尺寸兜底 |
| 取点层会消费下层点击 | 中：如果用户希望同时选中卡片 | 本期按确认结果消费点击；后续可加无障碍手势重放，截图后再 `dispatchGesture` 补发点击 |
| Android 14+/国产 ROM 的权限与保活限制 | 中：球消失/无法截屏 | 启动前逐项检查；每次会话重新授权；引导电池优化；通知常驻；真机矩阵验证 |
| 截图包含自身浮层 | 中：污染裁剪图 | 抓帧前隐藏球/标签，等待帧刷新；透明取点层除外 |
| 旋转/多屏坐标不一致 | 中：框偏 | 统一屏幕像素模型；尺寸/旋转变化 resize 现有 VirtualDisplay 并更换 surface；真机测试 |
| token 的发放方式 | 中：用户要手动配置才能用 | MVP 设置页手动录入+测试；后续可改为服务端分发/短效 token；token 泄露风险由 HTTPS 与会话/有效期控制 |
| 同图标魔灵（如 Homunculus 形态） | 低：标签可能不唯一 | 以 API 的 notes/candidates 标记，后续可在浮层增加候选切换或显示名字 |
| 服务端 API 变更/不可用 | 中 | 客户端只依赖稳定字段；超时与错误映射；不改变后端；版本化兼容测试 |
| APK 体积（若引入 OpenCV） | 低 | 纯 Kotlin 优先；必须引入时按 ABI 拆分或裁剪 |

确认结果已写入第 2.2 节：A1 单次取点且消费点击、A2 整格裁剪包含边框和星带、A3 只显示标签、最低 API 26、token 手动填写。未决事项只剩实现过程中发现的兼容性问题；若需要改动这些已确认行为，再单独提出。

## 8. 环境（2026-12-30 已就绪）

- JDK 17 已由 Homebrew 安装：`/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home`（`/usr/libexec/java_home` 仍找不到，因此构建脚本必须显式设置 `JAVA_HOME`）。
- Android SDK 位于 `/Users/pantianyou/android-sdk`，含 platform-tools、`platforms;android-35`、`build-tools;35.0.0` 与 cmdline-tools；构建脚本显式设置 `ANDROID_HOME`/`ANDROID_SDK_ROOT`。`adb` 位于 `/opt/homebrew/bin/adb`。
- 需要一台 Android 8–15 真机或模拟器做 MediaProjection/悬浮窗测试；MediaProjection 不能靠单元测试代替。
- 服务端需能访问（或本机启动 `./bin/sw-server`）并拿到有效 token；图片匹配接口以 README 中的 `POST /api/search` 为准。
- 若在 CI 构建，需要为 GitHub Actions 配置 JDK/SDK 和（release 时）签名 secrets。

## 9. 参考

- `README.md`：Web API 快速开始、token 获取、图片搜索示例。
- `API.md`：`/api/search` 请求/响应字段、认证与错误码。
- `IMAGE_MATCHING.md`：头像格检测、颜色/结构校验、`matched && verified` 的用法和已知限制。
- `tests/fixtures/`：现有匹配测试图片；Android 检测器还需补充游戏整屏截图样例（建议放 `tests/fixtures/android/` 或 `apk-src/app/src/test/resources/`）。

## 10. 实施与验收记录（2026-12-30）

### 10.1 已交付

- Android 工程：`apk-src/`，包含授权引导、前台服务、悬浮球、取点层、MediaProjection 截屏、边框检测与裁剪、API 客户端、标签浮层、设置页与调试设置。
- 构建脚本：`scripts/build-apk.sh`（显式设置 JDK/SDK，产物复制到 `dist/` 并生成 SHA-256）。
- 已生成产物：
  - `dist/sw-helper-0.1.0-debug.apk`（applicationId 带 `.debug`）
  - `dist/sw-helper-0.1.0-release.apk`（本机未提供 release keystore，当前使用 debug key 签名）
  - 对应 `.sha256` 文件
- 使用/授权/构建/已知限制文档：`apk-src/README.md`。

### 10.2 自动化验证

- `./gradlew :app:testDebugUnitTest` 通过（SettingsValidation、SearchApi、CardFrameDetector 共 12 个测试）。
- `./gradlew :app:assembleDebug`、`:app:assembleRelease`、`:app:lintVitalRelease` 通过。
- `./gradlew :app:lintDebug`：0 errors，16 warnings（主要是依赖有新版本、`getIdentifier`、国际化格式等非阻断项）。
- APK 校验脚本可生成并验证 SHA-256。

### 10.3 模拟器烟测（Android 15 / API 35，Google APIs，arm64-v8a）

验证过的路径：

- 安装 debug APK，逐项授予悬浮窗、通知、电池优化；启动服务时出现系统投屏授权弹窗，Android 14+ 默认选项为 “Entire screen”。
- 悬浮球为黑色圆形背景 + 橙色按钮 + 白色准星；可拖动并在松手后吸附到最近一侧；横竖屏切换后仍可见、仍可操作。
- 点球进入取点态（橙色外圈），再点球可取消；取点这一次不转发给下层 Chrome 页面。
- 在 Chrome 测试页上用真实魔灵图标（17415 Rahul、20505 Nephthys）验证：
  - Rahul → 卡片上方显示“群体清除 / 体力输出手”；
  - Nephthys → 上方显示“控制辅助”；
  - 空白区域 → “未识别到魔灵”；
  - 默认显示 10 秒后自动消失；把设置改为 3 秒保存后，标签约 3 秒后消失。
- 测试连接使用本机 `http://127.0.0.1:7799` 的 `/api/search`，测试成功；取图请求可被服务端日志看到。
- 横屏状态下也能截屏、识别并显示标签；MediaProjection 使用 `onCapturedContentResize` 调整已有 VirtualDisplay 并更换 ImageReader surface，没有重建 VirtualDisplay，因此没有触发 “Reusing token”。
- 悬浮球运行时打开设置页正常显示（Token 输入框已改为普通文本输入），可修改并保存时长。
- 从 APP 首页停止悬浮球后，服务记录消失、悬浮球和通知移除，首页回到“未运行”。

### 10.4 验证中发现并修正的兼容性问题

1. **Android 14+ 投屏授权默认不是整屏**：`createScreenCaptureIntent()` 默认允许用户选单应用；已改用 `MediaProjectionConfig.createConfigForDefaultDisplay()` 请求默认显示器的整屏，弹窗默认 “Entire screen”。
2. **targetSdk 34+ 每个投屏 token 只能建立一个 VirtualDisplay**：旋转时重建 VirtualDisplay 会被系统判定为复用 token 并使投屏停止。已改为 `VirtualDisplay.resize()` + `setSurface()` 复用同一会话；横竖屏切换实测服务不中断。
3. **Android 14+ 屏幕共享时隐藏含密码输入框的整窗**：Token 输入框使用 `textPassword` 会导致设置页在投屏期间整窗变黑（并显示 “App content hidden from screen share for security”）。已改为普通文本输入；Token 仍加密保存。
4. **Android 12+ 非可触摸浮层的穿透限制**：标签窗改为仅包住标签内容的小窗口、`FLAG_NOT_TOUCHABLE` 并把窗口 alpha 设为 0.8，避免整屏窗口挡住下面应用的触摸，并符合系统穿透阈值。

### 10.5 仍需真机补测

- 真实游戏内头像格的识别率（当前模拟器用 Chrome 页面 + 真实图标 + 金色边框做替代；检测器还需用真实整屏截图补样例并调参）。
- Android 8–13 上的权限、投屏授权与会话行为；国产 ROM 的保活/悬浮窗限制。
- 系统状态栏手动停止投屏、连续快速取图、不同 DPI/屏幕比例、折叠屏形态。
- 正式发布前换用独立 release keystore 重新签名并校验安装/升级。
