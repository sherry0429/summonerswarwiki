# 图片搜索实现与误识别控制

本文说明图片搜索的完整流程，以及如何避免把非目标图片误识别成魔灵图标。当前实现位于 Go 的 [src/internal/imgutil/fingerprint.go](src/internal/imgutil/fingerprint.go)、[src/internal/matcher/matcher.go](src/internal/matcher/matcher.go) 和 [src/internal/store/search.go](src/internal/store/search.go)；旧版 Python 实现 [matcher.py](matcher.py) 保留作参考和回归对照。

图标资源当前存储在 SQLite 的 `monster_assets` 表（BLOB、MIME、尺寸、SHA-256 等），由 Go 服务在启动或图标更新后加载为内存索引；`bak/images/` 是迁移前的归档。界面展示的 `icon` 资产统一使用觉醒后头像；基础形态另存一份觉醒前 `match` 资产，仅用于识别玩家上传的觉醒前图标。管理后台上传/替换图标时会更新资产表并重建索引；运行时不再需要独立的 `images/` 目录。

## 1. 目标与约束

输入图片可能来自不同渠道，常见差异包括：

- 尺寸不同（16×16 到 300×300，甚至更大的截图）
- 轻微模糊、JPEG 压缩、亮度/对比度变化
- 中心裁剪、四周带纯色边框、图标不在正中
- 不同截图工具产生的白边/黑边

目标是在这些变化下仍然找到正确魔灵，同时对**非魔灵图片**保持拒绝能力。

## 2. 总体流程

```text
上传图片 / base64
        │
        ▼
解码 → EXIF 纠正 → 透明背景合成白底
        │
        ▼
超大图降采样（最长边 ≤ 1200）
        │
        ▼
裁掉四周纯色边框
        │
        ▼
检测游戏内头像格（星级行 + 金色边框）
        │
        ▼
中心正方形 + 5 级中心裁剪
        │
        ├── 颜色布局指纹（32×32，亮度 + 双对立色）
        ├── 全图感知哈希（63-bit DCT）
        └── 每个裁剪的感知哈希（结构校验）
        │
        ▼
颜色相关度排序 + 全图 pHash 加权
        │
        ▼
对候选做逐裁剪 pHash 结构校验
        │
        ▼
返回 best + candidates + verified + score/margin
```

核心代码：

- `to_rgb()`：EXIF 方向纠正，透明图合成白底
- `trim_uniform_border()`：裁掉纯色边框
- `center_square()` / `crop_fraction()`：中心裁剪
- `colour_vector()`：颜色布局指纹
- `phash_vector()`：感知哈希
- `query_fingerprint()`：查询图指纹
- `detect_monster_tile()`：检测 PvP 头像格（星级/等级/边框）
- `ImageMatcher.search()`：图库匹配、候选排序、结构校验

## 3. 颜色布局指纹

每个裁剪缩放到 32×32，并做轻微高斯模糊（σ=0.7）。然后转换为三个通道：

```text
L  = 0.299R + 0.587G + 0.114B   （亮度）
C1 = R - G                       （红绿对立）
C2 = (R + G) / 2 - B             （黄蓝对立）
```

三个通道整体去均值、除标准差，得到长度 3072 的向量。两个向量用点积（归一化相关）比较：

- 对整体亮度/对比度变化不敏感
- 对颜色分布和图案布局敏感
- 计算量小，适合 2000+ 图标全量比较

图库为每张图标保存 5 个裁剪（100% / 90% / 80% / 70% / 60%）。查询图还会额外保留“去边框整图”和“中心方形”候选。匹配时**查询的每个候选裁剪 × 图库的每个裁剪**取最大相关，因此：

- 查询图带白边 → 去边框/中心裁剪能对齐图库
- 查询图是局部放大 → 图库的中心裁剪能对齐查询
- 图标略微偏心 → 多个候选裁剪提供容错

## 4. 感知哈希

感知哈希（pHash）取 32×32 灰度图的 DCT 低频 8×8 块，去掉 DC 后按中位数二值化，得到 63 bit。

用途：

1. **排序辅助**：全图 pHash 以 10% 权重加入颜色得分，帮助区分颜色相近的魔灵。
2. **结构校验**：对每个查询裁剪和图库裁剪分别计算 pHash，取最大相似度作为 `verify_hash_score`。

为什么需要逐裁剪 pHash：

- 全图 pHash 对取景变化非常敏感，单独使用会在裁剪/带边框时失效。
- 逐裁剪 pHash 可以在对齐后的裁剪上比较结构，既保留对模糊/JPEG 的鲁棒性，又能拒绝“只是颜色像”的非魔灵图片。

## 5. 得分与验证

排序得分：

```text
rank_score = colour_score + 0.10 × full_image_hash_score
```

结构校验得分：

```text
verify_hash_score = max(所有查询裁剪 × 所有图库裁剪的 pHash 相似度)
```

`verified` 条件：

```text
普通图片：
  rank_score >= 0.55
  且
  verify_hash_score >= 0.65

游戏内头像格（检测到星级/等级/边框）：
  rank_score >= 0.55
  （跳过 pHash 门槛，原因见 6.2.1）
```

API 中的 `matched` 还会要求魔灵有名称元数据。

返回字段：

| 字段 | 含义 |
|---|---|
| `score` | 排序综合得分 |
| `colour_score` | 颜色布局相关度，约 0–1 |
| `hash_score` | 全图 pHash 相似度，约 -1–1 |
| `verify_hash_score` | 逐裁剪结构校验得分，约 -1–1 |
| `verified` | 是否通过结构校验 |
| `confidence` | 颜色相关度百分比（仅供参考） |
| `margin` | 第一名相对下一名的领先分差 |

> `confidence` 不是概率。判断是否可信应优先看 `matched`、`verified`、`verify_hash_score`，再看 `margin` 和候选列表。

## 6. 如何避免非目标图片的误识别

### 6.1 颜色得分单独不可靠

对 2016 张图标和一批 macOS UI 图标、噪声、渐变、文字图片做过测试：

- 很多非魔灵图片的 `colour_score` 可以达到 0.90–0.98
- 纯文字图片甚至能到 0.98

原因是颜色布局指纹只比较低分辨率颜色分布，平滑图片/UI 图标很容易和某些魔灵的颜色分布相似。所以**不能只用颜色得分判断是否匹配**。

### 6.2 结构校验是主要防线

逐裁剪 pHash 对真实图标和非图标有明显区分：

| 图片类型 | `verify_hash_score` 范围 |
|---|---|
| 真实图标：缩放/JPEG/裁剪/边框 | 约 0.87–1.00，中位数 1.00 |
| 真实图标：轻度/中度模糊 | 约 0.87–1.00 |
| 真实图标：重度模糊 | 约 0.49–1.00，中位数约 0.94 |
| 非魔灵 UI 图标/噪声/渐变/文字 | 约 0.02–0.62，最高约 0.62 |

因此使用 `verify_hash_score >= 0.65` 作为结构门槛，可以把这次测试中的非魔灵图片全部拒绝，同时保留绝大多数真实图标。

### 6.2.1 游戏内头像格（PvP 选人界面）

线上客户端发来的查询往往不是干净的 100×100 图标，而是 PvP 选人界面的**魔灵头像格**：约 195×195、金色圆角边框，上方一条 5/6 颗品红色星星，右下角等级数字（如 `40`），左下角元素徽章。星星、等级、徽章和边框合计遮住约三分之一的画面。

用两张真实对局截图（2772×1280）中的 9 个头像格实测：

| 指标 | 结果 |
|---|---|
| 颜色得分 Top-1（不筛元素） | **8/9**；t2_3 把 Light 的 Ahmed（0.801）排在 Wind 的 Shahat（0.777）前面 |
| 旧规则 `verify_hash_score >= 0.65` | **只有 3/9 通过**（0.49–0.75） |
| 旧 API `matched` | 约 **33%**，其余被当作“非目标图片” |
| 元素优先（徽章 → 元素 → 排序） | **9/9 Top-1，9/9 `verified`** |

这里有两个独立问题：

1. **结构校验被 UI 遮罩系统性压低**：pHash 比较整块低频结构，星星和等级文字对比度远高于原画，正确图标的分数也会掉到 0.49–0.75，和错误候选（0.30–0.62）重叠，无法靠调阈值分开。
2. **属性会排错**：t2_3 的黄色徽章是 Wind，但颜色排序把同为浅色系的 Light 的 Ahmed 排在 Shahat 前面；只靠整图颜色无法稳定区分同家族元素。

处理方式（`matcher.detect_monster_tile()`）：

1. 只接受近似正方形（`min/max >= 0.75`）的查询；
2. 在上半部分搜索一条**足够密、足够宽**的品红色横带（星级行）；
3. 要求四周存在**低方差的金色边框**（边框是 UI 资源，颜色均匀；自然图标边缘通常是画面内容，方差高）。

三项同时满足才判定为头像格。星带的密度/宽度也被限制在头像格的稳定区间内（0.17–0.26 / 0.58–0.78），这样对 2016 张图标**零误判**；两张整屏截图因宽高比 0.46 被正确排除。

命中头像格后：

- 仍用原颜色指纹排序（实测整格比中心裁剪更稳，裁掉星星反而会让 Angela/Shahat 这类图标掉出 Top-1）；
- 先按元素徽章确定属性，再只在该属性的图库里排序（见下节）；
- `verified` 跳过 pHash 门槛，只保留 `rank_score >= 0.55`；
- 响应结构与普通图片搜索完全一致，不增加字段。

#### 元素优先匹配（先属性，再魔灵）

头像格左下角的元素徽章是可靠的属性来源。`DataStore.rebuild()` 把有图标的魔灵按属性分到 `element_ids`；`search_card()` 先读徽章，再只在该属性的候选集里排序（`ImageMatcher.search(..., allowed_ids=...)`）。这样不会出现“火属性卡匹配到水属性魔灵”，也不再需要下游做人工确认。

徽章判定（`matcher._badge_element_hint()`）：

| 徽章 | 元素 |
|---|---|
| 红 | Fire |
| 蓝 | Water |
| 黄 | Wind |
| 白/银 | Light |
| 紫 | Dark |

**风是黄色徽章，光是白色/银色徽章，视觉差异明显，不能合并。** 9 张实测徽章全部读对（4 张 Fire、3 张 Wind、1 张 Water、1 张 Dark），另有合成白徽章测试覆盖 Light 分支。

这一改动直接修正了一个真实误判：第二张截图右下角的卡是 **Shahat (Wind)**，黄色徽章；旧逻辑把黄色当成“风/光未定”，让 Light 的 Ahmed 以 0.801 排在 Shahat（0.777）前面。按“先属性、再魔灵”后，候选集只剩 Wind，返回 Shahat。

已知限制：

- **不拆分整屏截图**。如果客户端直接发 2772×1280 的对局截图，宽高比检查会拒绝；需要客户端先裁出单个头像格，或后续增加多格检测。
- 头像格只能证明“这是魔灵图标”，不能区分图库中缺图的魔灵；缺图魔灵仍可能被识别成最相近的已有图标。

### 6.3 相同图标分组

数据集中存在“不同魔灵共用同一张图标”的情况（例如 Homunculus 的不同形态，当前 8 组）。这类图片仅凭图像无法区分，因此：

- 不会武断只返回一个名字
- 返回所有同图标魔灵，标记 `same_icon: true`
- 在 `notes` 中说明“N 个魔灵使用相同图标”
- 主记录按 Pick 率选择展示，但候选列表保留全部同图标名称

### 6.4 缺图魔灵不参与匹配

没有图标的魔灵：

- 不进入 `image_index`
- 永远无法被图像搜索命中
- 按名称/ID 查询时返回占位图

这样可以避免“缺图魔灵用空指纹参与匹配”造成的随机命中。

### 6.5 返回候选而不是强行单选

图片搜索返回：

- `monster`：主候选
- `candidates`：最多 `top_k` 个候选（含得分、结构分、排名、同图标标记）
- `margin`：第一名与下一名的差距
- `notes`：未通过校验、同图标等提示

下游可以：

```text
if (matched && verified) 接受主候选
else if (verify_hash_score >= 0.60) 人工/二次确认
else 视为非目标图片
```

如果主候选和下一名分数非常接近（`margin` 很小），建议结合候选列表和名称判断，而不是盲目相信第一名。

### 6.6 数据层校验

- `matched=false` 时仍返回候选，但不会声称匹配成功
- 非魔灵图片会带提示：“未通过图标结构校验，可能不是目标魔灵图标”
- 名称/ID 搜索不受图像校验影响，仍返回准确记录

## 7. 精度数据

`tools/eval_matcher.py` 在 2016 张图标上随机抽样 250 张，做多种退化后测试 Top-1 / Top-5：

| 变换 | Top-1 | Top-5 |
|---|---:|---:|
| 缩放 24–300 px | 99.6% | 100% |
| 高斯模糊 σ=0.4–2.5 | 99.6% | 100% |
| JPEG q=10–85 | 99.6% | 100% |
| 中心裁剪 70%–95% | 98.8% | 100% |
| 纯色边框 5%–30% | 99.6% | 100% |
| 亮度/对比度 ±30% | 99.6% | 100% |
| 缩放+模糊+JPEG 组合 | 99.6% | 100% |
| 重度模糊 σ=1.5–4.0 | 91.6% | 94.4% |
| 重度组合退化 | 84.4% | 88.4% |

Top-1 未命中的情况主要来自数据集中原本就完全相同的图标；这类查询会返回同图标分组。

结构校验测试：

- 真实图标（缩放/模糊/裁剪/边框）`verify_hash_score` 通常为 0.87–1.00
- 非魔灵图片（UI 图标、噪声、渐变、文字、棋盘格）最高约 0.62
- 因此 0.65 的门槛可以在不牺牲常规场景的情况下拒绝非目标图片

## 8. 误识别仍可能发生的场景

即使有结构校验，以下情况仍可能失败或需要人工确认：

1. **极端模糊/极低分辨率**：细节被完全抹掉，结构分可能低于 0.65。
2. **旋转、镜像、翻转**：当前指纹不具备旋转/镜像不变性。
3. **大幅遮挡/裁掉主体**：只剩局部颜色块，颜色可能相似但结构不完整。
4. **包含多个魔灵的大截图**：建议先裁剪到目标图标，否则中心裁剪可能取到错误区域；当前不会自动拆格。
5. **非官方画风/3D 渲染/同人图**：与图标结构差异大，可能无法通过结构校验。
6. **完全相同图标的不同魔灵**：只能返回分组，不能仅凭图像区分。
7. **同家族风/光元素**：头像格上共用黄色徽章，可能只能返回同家族候选，需要下游确认。

## 9. 阈值调优

关键阈值在 `src/internal/imgutil/fingerprint.go` 顶部（旧版 Python 见 `matcher.py`）：

```go
const (
	VerifyHashThreshold = 0.65
	MinMatchScore       = 0.55

	// 头像格检测
	tileAspectMin      = 0.75
	tileBandDensityMin = 0.17
	tileBandDensityMax = 0.26
	tileBandSpanMin    = 0.58
	tileBandSpanMax    = 0.78
	tileFrameStdMax    = 0.18
)
```

- 降低 `VERIFY_HASH_THRESHOLD`：接受更多模糊图片，但非目标图片误接受风险上升。
- 提高 `VERIFY_HASH_THRESHOLD`：更严格地拒绝非目标图片，但重度模糊的真实图标可能被拒绝。
- 如果业务更怕误识别，建议提高到 `0.70`；如果更怕漏识别，可降低到 `0.60`，但下游应结合候选和 `margin` 二次确认。
- 头像格四项阈值只影响“是否为头像格”的判断。若客户端会裁剪/缩放头像格导致边框噪声变大，可适当提高 `TILE_FRAME_STD_MAX`；若出现非魔灵图片误判为头像格，优先收紧 `TILE_BAND_DENSITY_MIN/MAX` 或 `TILE_BAND_SPAN_MIN/MAX`。

## 10. 下游接入建议

1. 优先使用 `matched && verified` 作为自动接受条件。
2. 不要只看 `confidence`；它只是颜色相关度，非概率。
3. 对 `verify_hash_score` 在 0.60–0.65 之间的结果做人工确认。
4. 对 `margin` 很小且候选很多的查询，展示候选列表而不是直接采用第一名。
5. 如果已知 `monster_id` 或名称，优先使用 ID/名称搜索，图像搜索只作为兜底。
6. 上传前尽量裁剪到单个魔灵头像格，避免大截图/多主体。

## 11. 代码位置

| 文件 | 内容 |
|---|---|
| [src/internal/imgutil/fingerprint.go](src/internal/imgutil/fingerprint.go) | 指纹原语、头像格检测 |
| [src/internal/matcher/matcher.go](src/internal/matcher/matcher.go) | 图库索引、匹配、结构校验 |
| [src/internal/store/search.go](src/internal/store/search.go) | API 参数、`matched`/`verified` 输出 |
| [src/internal/store/admin.go](src/internal/store/admin.go) | 图标上传/替换、资产表写入与重建 |
| [src/internal/server/admin.go](src/internal/server/admin.go) | 管理后台上传接口 |
| [src/internal/store/store.go](src/internal/store/store.go) | 图标扫描、动态重建 |
| [src/internal/server/server.go](src/internal/server/server.go) | HTTP 路由与请求解析 |
| [main_test.go](src/main_test.go)、[src/internal/matcher/matcher_test.go](src/internal/matcher/matcher_test.go)、[src/internal/store/store_test.go](src/internal/store/store_test.go) | Go 接口、匹配、资产与管理后台测试 |
| [matcher.py](matcher.py)、[data_store.py](data_store.py)、[server.py](server.py) | 旧版 Python 实现（保留参考） |
| [tests/test_matcher.py](tests/test_matcher.py) | 缩放/模糊/裁剪/边框/非魔灵测试 |
| [tests/test_tile_match.py](tests/test_tile_match.py) | 真实 PvP 头像格回归测试（9 张，含 manifest） |
| [tests/test_api.py](tests/test_api.py) | API 图片搜索、非魔灵拒绝、base64、噩梦字段 |
| [tools/eval_matcher.py](tools/eval_matcher.py) | 干净图标的退化精度评测 |
| [tools/eval_tiles.py](tools/eval_tiles.py) | 真实 PvP 头像格评测（旧/新校验对比） |
