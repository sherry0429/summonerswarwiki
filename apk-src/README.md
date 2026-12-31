# 魔灵识图 Android 客户端

悬浮球取图 → 裁剪魔灵卡片 → 调用本项目的 `POST /api/search` → 在卡片上方显示返回标签。

交互与本期确认范围：

- 悬浮球为黑色圆形背景 + 橘色按钮，可拖动、吸边。
- 点球进入取点态，再点目标卡片；这次点击由 APP 消费，不会传给下层游戏。
- 取点后由 MediaProjection 截一帧，检测卡片外框并**整格裁剪（保留边框与顶部星带）**。
- 只上传裁剪后的卡片图（PNG，最长边最多 512px，data URL 形式）。
- 标签默认显示 10 秒，可在设置页改为 1–60 秒；显示在卡片边框上方，不拦截触摸。
- 只显示标签；不显示魔灵名、候选图或候选列表。识别失败时在同一位置显示简短提示。

## 环境

- Android SDK platform 35、build-tools 35.0.0（`/Users/pantianyou/android-sdk` 已安装）
- JDK 17（本机：`/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home`）
- Android 8.0（API 26）及以上设备

`/usr/libexec/java_home` 在当前机器上找不到 JDK，构建脚本会显式设置 `JAVA_HOME`。

## 构建

从仓库根目录执行：

```bash
./scripts/build-apk.sh --variant debug
```

产物：

```text
dist/sw-helper-0.1.0-debug.apk
dist/sw-helper-0.1.0-debug.apk.sha256
```

release 构建：

```bash
ANDROID_KEYSTORE_PATH=/path/to/release.jks \
ANDROID_KEYSTORE_PASSWORD=... \
ANDROID_KEY_ALIAS=... \
ANDROID_KEY_PASSWORD=... \
./scripts/build-apk.sh --variant release --version 0.1.0 --version-code 1
```

没有提供 release keystore 时，release 构建会回退使用 debug 签名（APK 可直接安装，但签名不适合作为正式发布密钥）。debug 构建的 applicationId 追加了 `.debug`，可与 release 版本共存。

也可以直接构建：

```bash
cd apk-src
JAVA_HOME=/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home \
ANDROID_HOME="$HOME/android-sdk" \
./gradlew :app:assembleDebug
```

## 使用步骤

1. 安装 APK：`adb install -r dist/sw-helper-0.1.0-debug.apk`
2. 打开“魔灵识图”，按页面逐项授权：
   - 悬浮窗（必须）
   - 通知（Android 13+，必须）
   - 电池优化（建议）
3. 进入“设置”，填写服务地址与访问 Token，先点“测试连接”确认可用。
   - 默认地址：`https://summonerswarwiki.top:8443/swapii`
   - Token 从服务启动日志或 `t_users` 表获取；保存为 Android Keystore 密钥加密的 AES-GCM 密文，SharedPreferences 中不写明文。
   - Token 输入框使用密码样式（`textPassword`），保存后不回显；再次打开设置时输入框为空，留空保存表示保持原 Token 不变。Android 14+ 会因此把含密码框的窗口从屏幕共享中隐藏，这是预期的安全行为。
4. 返回首页点“启动悬浮球”，在系统弹窗中同意屏幕捕获。
5. 点悬浮球（橘色描边表示待取点），再点魔灵卡片。
6. 标签出现在卡片上方，默认 10 秒后消失；可在设置中改变时长。
7. 停止：点通知里的“停止”，或回到 APP 点“停止悬浮球”。

调试构建允许 `http://` 局域网地址；release 构建默认只允许 HTTPS（target 35 的 cleartext 默认策略）。

## 代码结构

```text
app/src/main/java/top/poecurrency/swhelper/
  MainActivity.kt                 # 授权引导、启动/停止、状态
  SettingsActivity.kt             # URL/Token/时长/调试设置
  data/SettingsStore.kt           # 配置读取与写入
  data/TokenStore.kt              # Token 的 Keystore 加密存储与旧数据迁移
  data/SettingsValidation.kt      # 纯逻辑校验（可单测）
  overlay/BallWindow.kt           # 黑底橘色悬浮球，拖动与吸边
  overlay/TapCaptureOverlay.kt    # 全屏透明单次取点层
  overlay/TagResultWindow.kt      # 标签/加载/错误浮层，10 秒定时
  capture/ScreenCaptureController.kt  # MediaProjection + VirtualDisplay + ImageReader
  vision/CardFrameDetector.kt     # 边缘/方框评分，纯 Kotlin，可 JVM 单测
  vision/CardFrameLocator.kt      # ROI 裁剪、缩放、坐标回映与回退方案
  service/FloatingBallService.kt  # 前台服务与取图→识别→显示的流程
  network/SearchApi.kt            # POST /api/search、认证、错误映射
  util/DebugArtifacts.kt          # 调试标注截图
```

## 设计要点

- **取点**：悬浮球本身收不到球外触摸，所以点球后临时添加一个全屏透明、可触摸的 overlay，只接受一次触点（或滑动手势/超时/再点球取消）。取点这一次由 APP 消费。
- **截屏**：使用 `MediaProjection`，服务在 `startForeground(... FOREGROUND_SERVICE_TYPE_MEDIA_PROJECTION ...)` 之后创建虚拟屏幕。Android 14+ 每次会话都必须在 Activity 里重新征得同意。抓帧前先隐藏悬浮球和旧标签窗，等待 2–3 帧（120ms）再取最新帧。
- **边框定位**：在下采样后的点击周围 ROI 内做 Sobel 边缘图和“四边连续性”方框评分，找到包含触点的最佳方框；低置信时用点击中心固定尺寸裁剪作为回退。API 返回 `matched=false` 时最多再用回退/候选框重试一次。`matched && verified` 是唯一自动接受条件。
- **识别**：`POST {baseUrl}/api/search`，JSON 体含 `image_base64`、`embed_images=none`、`top_k=8`，请求头 `X-Auth-Token`；超时 3s/12s，协程可取消，新取图会取消旧请求。
- **显示**：标签窗是非焦点、不可触摸的 overlay（`FLAG_NOT_FOCUSABLE | FLAG_NOT_TOUCHABLE`）。有标签时逐行显示；无标签提示“暂无标签”；`matched=false` 提示“未识别到魔灵”。设置里的显示时长在下次显示时读取。
- **服务生命周期**：前台服务常驻通知，含停止动作；用户从系统状态栏停止投屏时服务停止并移除悬浮球。服务被系统杀死后不自动重启（需要重新授权投屏）。
- **隐私**：不上传整屏，只上传裁剪后的卡片图；token 只在请求头里，不写日志。
- **不使用的权限**：不需要存储权限；调试截图写到 APP 的外部文件目录，不写相册。

## 测试

```bash
cd apk-src
JAVA_HOME=/opt/homebrew/opt/openjdk@17/libexec/openjdk.jdk/Contents/Home \
ANDROID_HOME="$HOME/android-sdk" \
./gradlew :app:testDebugUnitTest
```

当前自动化测试覆盖：

- `SettingsValidationTest`：URL 与显示时长范围校验。
- `SearchApiTest`：请求路径/认证头/JSON 字段、标签解析、`matched=false`、401 映射、测试连接请求。
- `CardFrameDetectorTest`：合成卡片截图上的单卡定位、相邻卡区分、靠边点击、空背景不误判。

已在 Android 15（API 35，Google APIs，arm64-v8a）模拟器上完成烟测：悬浮窗/通知/投屏授权、整屏投屏、悬浮球显示/拖动/吸边、点球取点、横竖屏切换（MediaProjection 会话保持，VirtualDisplay 走 resize 而不是重建）、Chrome 中显示测试卡片后识别并展示标签、默认 10 秒与配置为 3 秒的自动消失、空区域“未识别到魔灵”、停止悬浮球。测试记录见 `PLAN.md` 第 10 节。

仍需在真机上补测：

- 游戏内真实卡片的边框定位准确率（可打开“调试模式”，把 `case-*.jpg` 标注截图从 APP 外部文件目录取回调参）；
- Android 8–13 与国产 ROM 的授权/保活差异；
- 系统状态栏停止投屏、连续快速取图、不同屏幕比例与折叠屏形态。

## 已知限制

- 取点点击不会转发给下层游戏（本期确认的行为）；如果以后需要同时选中卡片，可增加无障碍手势重放。
- 卡片检测假设卡框为轴对齐的正方形；游戏内头像格符合该假设。旋转/镜像卡片或非正方形边框可能需要增加候选或引入 OpenCV。
- 页面带 `FLAG_SECURE` 时截图会变黑（系统限制）。
- Android 14+ 每次启动悬浮球都需要重新同意屏幕捕获；这是系统要求，无法静默续期。
- Android 14+ 会把包含密码输入框的窗口从屏幕共享中隐藏；本 APP 的 Token 输入框因此使用普通文本输入，避免悬浮球运行时设置页变黑。
- 调试模式默认关闭；开启后每次取图都会在 APP 外部文件目录 `debug/` 下写一张标注 JPG，可能带来少量延迟。

## 相关文档

- [PLAN.md](PLAN.md)：完整开发计划、里程碑、风险与测试清单
- [../API.md](../API.md)：`/api/search` 请求与响应
- [../IMAGE_MATCHING.md](../IMAGE_MATCHING.md)：服务端头像格检测与匹配限制
