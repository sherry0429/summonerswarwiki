# 魔灵检索 API 文档

版本：1.2
默认基地址：`http://127.0.0.1:7799`  
数据格式：`application/json; charset=utf-8`  
认证：所有 `/api/*` 请求需要 `X-Auth-Token` 或 `Authorization: Bearer <token>`；token 来自 SQLite 的 `t_users` 表。
实现：Go 服务；运行时以 SQLite 为唯一数据源（图标以 BLOB 存于 `monster_assets`），二进制内嵌种子数据库和 Web 界面。

---

## 1. 快速开始

```bash
# 构建单文件服务（Web、数据库和图标内嵌）
./build.sh

# 读取 admin token（首次启动后运行数据库位于 src/db/summonerswar.db；启动日志也会打印）
TOKEN=$(sqlite3 src/db/summonerswar.db "SELECT token FROM t_users WHERE username='admin' ORDER BY id LIMIT 1")

# 名称搜索
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/search?name=Bastet'

# ID 搜索
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/search?monster_id=20511'

# 图片 base64 搜索（推荐 POST）
IMG=$(base64 -i bak/images/20505.png | tr -d '\n')
curl -s -X POST 'http://127.0.0.1:7799/api/search' \
  -H "X-Auth-Token: $TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"image_base64\":\"$IMG\",\"embed_images\":\"none\"}"
```

启动服务：

```bash
./bin/sw-server                 # 默认 http://127.0.0.1:7799/
./bin/sw-server --port 7799
./bin/sw-server --host 0.0.0.0  # 局域网访问，API 仍需 token
```

数据来自运行数据库：首次启动时如果数据库文件不存在，会把内嵌种子数据库复制到默认 `./src/db/summonerswar.db`（或用 `--db` / `--root` 指定位置），之后的 `/admin` 修改和图标上传都写入运行数据库。数据库文件变化后服务会自动重建内存索引，也支持 `POST /api/reload`。

`/api/*` 和 `/api/admin/*` 需要 token；静态页面、`/static/*` 和 `/images/*` 不需要 token。搜索页、列表页和管理后台由服务器注入 admin token，前端自动携带。管理后台位于 `GET /admin`；数据库结构见 [SCHEMA.md](SCHEMA.md)。

---

## 2. 通用约定

- 所有接口都允许跨域：`Access-Control-Allow-Origin: *`。
- JSON 响应使用 UTF-8，字段名区分大小写。
- 搜索参数三选一：`name`、`monster_id`、`image_base64`。
- 若同时提供多个搜索条件，优先级为：**图片 > monster_id > name**。
- 列表与搜索只返回觉醒后魔灵；同一家族/属性的觉醒前记录不会重复出现，传入觉醒前 `monster_id` 会自动解析为对应觉醒后 ID。
- `pick_rate`、`win_rate`、`ban_rate`、`lead_rate` 在魔灵统计中是 **百分数（0–100）**。
- 噩梦条目里的 `win_rate` 是 **小数（0–1）**，与源 JSON 一致。
- 请求体上限 32 MB；图片像素上限 4000 万。
- 缺少图标的魔灵仍可按名称/ID 查询，但不会进入图像匹配索引。

### 2.1 认证

所有 `/api/*` 请求必须携带以下任一头部：

```text
X-Auth-Token: <token>
Authorization: Bearer <token>
```

token 存储在 SQLite 的 `t_users` 表中，并与 `expires_at` 比较；缺失、无效或过期返回 HTTP 401。

`t_users` 表：

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | integer | 自增主键 |
| `mac` | string | 机器 MAC |
| `username` | string | 用户名（唯一） |
| `token` | string | 访问 token（唯一） |
| `created_at` | string | 创建时间（UTC ISO 8601） |
| `expires_at` | string | 过期时间（UTC ISO 8601） |

`tools/build_sqlite.py` 会保留已有 `t_users`；没有 admin 用户时会插入一条（默认过期时间 `2099-12-31T23:59:59+00:00`），也可用 `--token` 更新 admin token。运行中的鉴权以运行数据库为准。

---

## 3. 搜索接口

### 3.1 `GET /api/search`

查询参数：

| 参数 | 类型 | 必填 | 说明 |
|---|---|---|---|
| `name` | string | 否 | 魔灵名称，支持别名 `q`、`query`、`monster_name` |
| `monster_id` | integer | 否 | 魔灵 ID，支持 `20505` 或 `#20505`，支持别名 `id`；觉醒前 ID 自动解析为觉醒后 ID |
| `image_base64` | string | 否 | 图片 base64 或 data URL，支持别名 `image`、`base64` |
| `embed_images` | string | 否 | `none` / `primary` / `all`（默认） |
| `top_k` | integer | 否 | 图片候选数量，1–20，默认 8 |
| `nightmare_limit` | integer/string | 否 | 噩梦对局返回数量，默认 3；`0`/`all` 返回全部 |

> GET 传图片 base64 时，请对 `+` 做 URL 编码（`%2B`）；更推荐用 POST。

### 3.2 `POST /api/search`

支持三种请求体：

#### A. JSON（推荐）

```json
{
  "name": "Bastet",
  "embed_images": "none",
  "top_k": 8
}
```

```json
{
  "monster_id": 20511
}
```

```json
{
  "image_base64": "data:image/png;base64,iVBORw0KGgo...",
  "embed_images": "none",
  "top_k": 8
}
```

字段别名与 GET 相同；`image` / `base64` 可代替 `image_base64`，`q` / `query` / `monster_name` 可代替 `name`，`id` 可代替 `monster_id`。

#### B. 原始图片二进制

```bash
curl -s -X POST 'http://127.0.0.1:7799/api/search?embed_images=none&top_k=8' \
  -H "X-Auth-Token: $TOKEN" \
  -H 'Content-Type: image/png' \
  --data-binary @bak/images/20505.png
```

`Content-Type` 可以是 `image/*`、`application/octet-stream` 或 `binary/octet-stream`。

#### C. 表单

```bash
curl -s -X POST 'http://127.0.0.1:7799/api/search' \
  -H "X-Auth-Token: $TOKEN" \
  -H 'Content-Type: application/x-www-form-urlencoded' \
  --data-urlencode 'name=Bastet'
```

### 3.3 名称搜索

匹配顺序：

1. 名称完全匹配（不区分大小写）
2. 名称前缀匹配
3. 名称包含匹配
4. 家族名匹配

同一名称的不同元素/形态会全部返回；找不到时会尝试返回相近名称建议。

```bash
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/search?name=Bastet'
```

### 3.4 ID 搜索

```bash
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/search?monster_id=20511'
```

ID 不存在时返回 HTTP 200，`matched=false`，`monsters=[]`，并在 `notes` 中说明。

### 3.5 图片搜索

请求图片可以是：

- 原始 base64 字符串
- data URL（`data:image/png;base64,...`）
- POST 的图片二进制

返回最佳匹配和最多 `top_k` 个候选。完全相同的图标会作为同图标分组一起返回，并标记 `same_icon=true`。

```bash
IMG=$(base64 -i bak/images/20505.png | tr -d '\n')
curl -s -X POST 'http://127.0.0.1:7799/api/search' \
  -H 'Content-Type: application/json' \
  -d "{\"image_base64\":\"$IMG\",\"embed_images\":\"none\"}"
```

---

## 4. 搜索响应

### 4.1 顶层字段

| 字段 | 类型 | 说明 |
|---|---|---|
| `matched` | boolean | 是否匹配成功 |
| `match_type` | string | `image` / `id` / `name` |
| `confidence` | number/null | 图片相似度（0–99.9），名称/ID 搜索为 `null` |
| `score` | number/null | 图片综合得分（颜色相关 + 0.1 × 感知哈希），名称/ID 为 `null` |
| `margin` | number/null | 第一名相对下一名的领先分差，名称/ID 为 `null` |
| `verified` | boolean | 图片是否通过结构校验（非魔灵图片通常为 false） |
| `verify_hash_score` | number | 逐裁剪 pHash 结构校验得分，约 -1–1；普通图片默认门槛 0.65 |
| `query` | object | 本次查询信息 |
| `monster` | object/null | 主魔灵完整记录 |
| `image_url` | string/null | 主魔灵图片 URL |
| `image_base64` | string/null | 主魔灵图片 data URL（默认 `all` 时有值） |
| `nightmare_picks` | array | 图片搜索：主魔灵噩梦对局（默认前 3 组） |
| `nightmare_available` | boolean | 图片搜索：是否有噩梦对局数据 |
| `nightmare_total` | integer | 数据中实际存在的噩梦组合总数 |
| `nightmare_returned` | integer | 本次实际返回的组数 |
| `nightmare_limit` | integer | 本次使用的限制，0 表示全部 |
| `monsters` | array | 完整魔灵记录数组 |
| `candidates` | array | 候选摘要数组 |
| `suggestions` | array | 名称相近建议（仅名称搜索无结果时） |
| `notes` | array | 附加说明 |
| `elapsed_ms` | number | 服务端耗时（毫秒） |
| `index` | object | 当前索引统计 |

`query` 字段：

| 搜索类型 | `query` 示例 |
|---|---|
| 图片 | `{"type":"image","width":100,"height":100}` |
| ID | `{"type":"id","value":20511}` |
| 名称 | `{"type":"name","value":"Bastet"}` |

> 图片搜索的顶层 `nightmare_picks` / `nightmare_available` 是主魔灵记录的快捷别名；`monster` 内也有同样字段。无噩梦数据时为空数组 / `false`。

`monsters` 数量：

- 图片搜索：通常 1 条（主匹配）
- ID 搜索：0 或 1 条
- 名称搜索：0–20 条（同名/同家族全部返回）

### 4.2 `monster` 完整记录

| 字段 | 类型 | 说明 |
|---|---|---|
| `monster_id` | integer | 魔灵 ID |
| `id` | integer | 同 `monster_id` |
| `name` | string/null | 魔灵名称；基础形态记录统一为觉醒后名称 |
| `display_name` | string | 显示名；无名称时为 `Monster #<id>`；`7R1X` 这类风格化觉醒名回退显示家族名 |
| `element` | string/null | Water / Fire / Wind / Light / Dark |
| `family_name` | string/null | 家族名 |
| `family_id` | integer/null | 家族 ID |
| `natural_stars` | integer/null | 自然星级 |
| `image_filename` | string/null | 觉醒后源图标文件名（基础形态同样使用觉醒后头像） |
| `base_hp` | integer/null | 基础体力 |
| `base_attack` | integer/null | 基础攻击 |
| `base_defense` | integer/null | 基础防御 |
| `base_speed` | integer/null | 基础速度 |
| `crit_rate` | integer/null | 基础暴击率（百分数） |
| `tags` | array | 技能标签，元素为 `{key, label}` |
| `leader_skill_attribute` | string/null | 队长技能属性 |
| `leader_skill_amount` | integer/null | 队长技能数值 |
| `leader_skill_area` | string/null | 队长技能范围 |
| `leader_skill` | object | `{attribute, amount, area}` |
| `monster_community_summary` | array | 社区构筑摘要（可能为空） |
| `pick_rate` | number/null | Pick 率（百分数） |
| `win_rate` | number/null | 胜率（百分数） |
| `ban_rate` | number/null | Ban 率（百分数） |
| `lead_rate` | number/null | 队长率（百分数） |
| `pick_count` | integer/null | Pick 次数 |
| `win_count` | integer/null | 胜场数 |
| `ban_count` | integer/null | Ban 次数 |
| `lead_count` | integer/null | 队长次数 |
| `stats` | object/null | 上述统计字段的子对象；无数据时为 `null` |
| `has_stats` | boolean | 是否有 Pick 统计数据 |
| `image` | object | 图片对象，见 4.3 |
| `image_base64` | string/null | 主图 data URL，等同 `image.base64` |
| `image_url` | string | 图片 URL；缺图时为占位图 |
| `image_available` | boolean | 是否有真实图标 |
| `nightmare_picks` | array | 噩梦对局组合，默认只返回前 3 组 |
| `nightmare_available` | boolean | 是否有噩梦对局数据 |
| `nightmare_total` | integer | 实际存在的噩梦组合总数 |
| `nightmare_returned` | integer | 本次返回的组数 |

### 4.3 `image` 图片对象

| 字段 | 类型 | 说明 |
|---|---|---|
| `available` | boolean | 是否真实存在图标 |
| `filename` | string/null | 文件名，如 `20505.png` |
| `url` | string | `/images/20505.png` 或 `/static/placeholder.svg` |
| `base64` | string/null | data URL；默认 `all` 时总是有值 |

`embed_images`：

| 值 | 行为 |
|---|---|
| `none` | 所有 `base64` 为 `null`，只给 URL |
| `primary` | 主魔灵图片带 base64；噩梦对手图片只给 URL |
| `all`（默认） | 主魔灵、噩梦对手、候选图片都带 base64，响应较大 |

缺图时 `url` 为 `/static/placeholder.svg`，`available=false`；若要求 base64，则返回占位 SVG 的 data URL。

默认 `embed_images=all`。主魔灵记录、`nightmare_picks` 的每个对手、`candidates` 的每张图都会同时带 `image.base64` 和 `image_base64`。响应体积会比较大；如果只需要 URL，可显式传 `embed_images=none`。

### 4.4 `nightmare_picks` 噩梦对局

默认只返回前 3 组（`nightmare_limit=3`）。传 `nightmare_limit=0` 或 `all` 返回全部；`nightmare_total` 表示实际总数，`nightmare_returned` 表示本次返回数。

每个元素代表一组对手组合：

| 字段 | 类型 | 说明 |
|---|---|---|
| `rank` | integer | 排名（按 `pick_total` 降序） |
| `opponent1_monster_id` | integer | 对手 1 ID |
| `opponent2_monster_id` | integer | 对手 2 ID |
| `opponent1` | object | 对手 1 的简化魔灵对象 |
| `opponent2` | object | 对手 2 的简化魔灵对象 |
| `win_rate` | number/null | 胜率，小数 0–1 |
| `win_total` | integer/null | 胜场数 |
| `pick_total` | integer/null | 选取次数 |

对手简化对象字段：

`monster_id`、`id`、`name`、`display_name`、`element`、`family_name`、`pick_rate`、`image`、`image_base64`、`image_url`、`image_available`。

### 4.5 `candidates` / `suggestions` 候选摘要

基础字段：

| 字段 | 类型 | 说明 |
|---|---|---|
| `monster_id` | integer | 魔灵 ID |
| `name` | string/null | 名称 |
| `display_name` | string | 显示名 |
| `element` | string/null | 元素 |
| `family_name` | string/null | 家族名 |
| `pick_rate` | number/null | Pick 率 |
| `image` | object | 图片对象（含 base64） |
| `image_base64` | string/null | 图片 data URL |
| `image_url` | string | 图片 URL |
| `image_available` | boolean | 是否有真实图标 |
| `has_stats` | boolean | 是否有统计数据 |

图片搜索的候选额外字段：

| 字段 | 类型 | 说明 |
|---|---|---|
| `score` | number | 综合得分 |
| `colour_score` | number | 颜色布局相关度（约 0–1） |
| `hash_score` | number | 感知哈希相似度（约 -1–1） |
| `rank` | integer | 候选排名，从 1 开始 |
| `same_icon` | boolean | 是否与第一名使用完全相同的图标 |

---

## 5. 响应示例

> 下面示例为节省篇幅使用 `embed_images=none`；默认 `all` 时每张图片的 `base64` / `image_base64` 都是完整 data URL。

### 5.1 名称搜索

```json
{
  "matched": true,
  "match_type": "name",
  "confidence": null,
  "score": null,
  "margin": null,
  "query": {"type": "name", "value": "Bastet"},
  "monster": {
    "monster_id": 20511,
    "name": "Bastet",
    "element": "Water",
    "family_name": "Desert Queen",
    "pick_rate": 0.0904,
    "win_rate": 46.6436,
    "image": {
      "available": true,
      "filename": "20511.png",
      "url": "/images/20511.png",
      "base64": null
    },
    "image_url": "/images/20511.png",
    "nightmare_picks": [
      {
        "rank": 1,
        "opponent1_monster_id": 16811,
        "opponent2_monster_id": 25313,
        "opponent1": {
          "monster_id": 16811,
          "name": "Shi Hou",
          "element": "Water",
          "image_url": "/images/16811.png"
        },
        "opponent2": {
          "monster_id": 25313,
          "name": "Oliver",
          "element": "Wind",
          "image_url": "/images/25313.png"
        },
        "win_rate": 0.4111,
        "win_total": 273,
        "pick_total": 664
      }
    ]
  },
  "monsters": ["..."],
  "candidates": ["..."],
  "suggestions": [],
  "notes": [],
  "elapsed_ms": 3.2,
  "index": {"monsters": 2016, "icons": 2016, "stats": 993}
}
```

### 5.2 图片搜索

```json
{
  "matched": true,
  "match_type": "image",
  "confidence": 99.9,
  "score": 1.100001,
  "margin": 0.1262,
  "query": {"type": "image", "width": 72, "height": 72},
  "monster": {
    "monster_id": 20505,
    "name": "Desert Queen",
    "element": "Dark",
    "image_url": "/images/20505.png"
  },
  "image_url": "/images/20505.png",
  "nightmare_picks": [],
  "nightmare_available": false,
  "nightmare_total": 0,
  "nightmare_returned": 0,
  "nightmare_limit": 3,
  "monsters": ["..."],
  "candidates": [
    {
      "monster_id": 20505,
      "display_name": "Desert Queen",
      "element": "Dark",
      "pick_rate": null,
      "image_url": "/images/20505.png",
      "score": 1.100001,
      "colour_score": 1.0,
      "hash_score": 1.0,
      "rank": 1,
      "same_icon": false
    }
  ],
  "suggestions": [],
  "notes": [],
  "elapsed_ms": 11.2,
  "index": {"monsters": 2016, "icons": 2016, "stats": 993}
}
```

---

## 6. 辅助接口

### 6.1 `GET /api/status`

返回索引统计：

```json
{
  "ok": true,
  "monsters": 2016,
  "with_metadata": 2016,
  "icons": 2016,
  "missing_icons": 0,
  "stats": 993,
  "tagged": 1835,
  "database": "summonerswar.db",
  "image_index": 2016,
  "image_errors": 0,
  "build_seconds": 0.688,
  "build_count": 1,
  "duplicate_icon_groups": 8,
  "url_prefix": ""
}
```

`url_prefix` 是启动参数 `--base-path` 的值（默认空字符串）。通过 `/swapii/` 部署时应显示 `"/swapii"`。

### 6.2 `GET /api/monsters`

返回完整魔灵列表（独立列表页 `/list` 使用）。支持按属性、自然星级和名称/家族过滤，支持按基础属性排序，并可分页：

| 参数 | 说明 |
|---|---|
| `element` | 属性过滤，可逗号分隔，如 `water`、`fire,wind` |
| `stars` | 自然星级过滤，可逗号分隔，如 `5`、`3,4` |
| `tag` / `tags` | 标签过滤，可逗号分隔；支持 key（如 `aoe_immunity`）或中文标签（如 `群体免疫`） |
| `q` / `name` | 名称、家族或标签模糊过滤 |
| `sort` | 排序字段：`stars`、`hp`、`defense`、`speed`、`attack`、`crit`、`name`、`id`；默认 `stars` |
| `order` | `asc` / `desc`；默认 `desc` |
| `limit` | 返回数量，默认不限；最大 5000；`0` / `all` 表示不限 |
| `offset` | 跳过数量，默认 0 |

示例（按体力降序取第 2 页，每页 10 条）：

```bash
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/monsters?sort=hp&order=desc&limit=10&offset=10'
```

响应：

```json
{
  "ok": true,
  "total": 2016,
  "count": 10,
  "offset": 10,
  "limit": 10,
  "sort": "hp",
  "order": "desc",
  "filters": {"elements": [], "stars": [], "tags": [], "query": null},
  "monsters": [
    {
      "monster_id": 20511,
      "id": 20511,
      "name": "Bastet",
      "display_name": "Bastet",
      "element": "Water",
      "family_name": "Desert Queen",
      "natural_stars": 5,
      "base_hp": 11850,
      "base_attack": 637,
      "base_defense": 714,
      "base_speed": 101,
      "crit_rate": 15,
      "tags": [
        {"key": "speed_lead", "label": "抢先辅助"}
      ],
      "pick_rate": 0.0904,
      "has_stats": true,
      "image_url": "/images/20511.png",
      "image_available": true
    }
  ],
  "index": {"monsters": 2016, "icons": 2016, "stats": 993}
}
```

`total` 是过滤后的总数，`count` 是本次返回数量。列表记录不内嵌 base64 图片，只给 `image_url`；Web 列表页按 `limit=10` 分页请求。

标签 key：

| key | 标签 |
|---|---|
| `aoe_strip` | 群体清除 |
| `aoe_immunity` | 群体免疫 |
| `hp_damage` | 体力输出手 |
| `atk_damage` | 攻击输出手 |
| `breaker` | 强拆输出手 |
| `defense_break` | 破甲位 |
| `offturn_support` | 回合外辅助 |
| `speed_lead` | 抢先辅助 |
| `control` | 控制辅助 |
| `oblivion` | 忘却 |
| `interrupt` | 打断辅助 |
| `healer` | 恢复辅助 |
| `cleanse` | 解除状态 |

以上为初始种子数据中的标签；标签定义现在由 SQLite 的 `tags` 表管理，可在 `/admin` 中增删改查，新的标签会自动参与列表筛选和魔灵记录输出。

### 6.3 `POST /api/reload`

立即从当前运行数据库重建目录、统计、噩梦对局和图像索引（直接修改数据库或替换图标后可用）：

```bash
curl -s -X POST -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/reload'
```

返回与 `/api/status` 相同的结构，并带 `ok: true`。

> 服务器也会在搜索/列表请求前检查数据库文件 mtime（最多每秒一次），发生变化时自动重建；管理后台写入后会直接触发重建，因此通常不需要手动调用。

### 6.4 `GET /images/<id>.<ext>`

从 SQLite 的 `monster_assets` 表返回图标，例如 `GET /images/20511.png`。
图标不存在时返回 HTTP 200 + 占位 SVG，并带响应头 `X-Placeholder: 1`。

### 6.5 `GET /static/placeholder.svg`

默认占位图。

### 6.6 `GET /`

搜索界面，使用同一套 API。

### 6.7 `GET /list`

独立魔灵列表页，每页 10 条，支持属性/星级/标签筛选、基础属性排序和分页，并展示每个魔灵的技能标签。页面由服务器注入 admin token 到 `<meta name="sw-token">`，前端通过 `/api/monsters` 获取数据并自动携带 token。

### 6.8 `GET /admin`

管理后台页面。页面同样注入 admin token；通过 `/api/admin/*` 接口维护魔灵、标签、家族、统计、噩梦对局和图标。`/admin.html` 是同一页面的别名，`/admin/` 会 301 到 `/admin`。

---

## 7. 错误响应

错误响应统一为：

```json
{
  "matched": false,
  "error": "错误说明"
}
```

| HTTP 状态 | 场景 |
|---|---|
| 200 | 正常；`matched=false` 也表示查询完成但无匹配 |
| 400 | 参数缺失、ID 不是整数、base64/图片无法解析 |
| 401 | 缺少 token、token 无效或已过期 |
| 404 | 路由不存在 |
| 413 | 请求体超过 32 MB |
| 500 | 服务器内部错误 |
| 304 | 静态资源 ETag 未变化 |

---

## 8. 图像匹配说明

详细原理与误识别控制见项目根目录的 [IMAGE_MATCHING.md](IMAGE_MATCHING.md)。

匹配流程：

1. 解码图片，纠正 EXIF 方向，透明图合成白底。
2. 裁掉四周纯色边框。
3. 取中心正方形，并生成 100% / 90% / 80% / 70% / 60% 五级中心裁剪。
4. 每个裁剪缩放到 32×32，转成亮度 + 双对立色通道，做标准化颜色相关。
5. 额外计算 63-bit DCT 感知哈希，权重 10%。
6. 查询图的每个候选裁剪与图库的所有裁剪比较，取最大相关。

适用于：缩放、轻微模糊、JPEG 压缩、中心裁剪、纯色边框、亮度/对比度变化。

结构校验：逐裁剪 pHash 得分 `verify_hash_score` 必须 ≥ 0.65，且排序得分 ≥ 0.55，才会标记 `verified=true`；`matched` 还要求魔灵有名称。非魔灵图片通常为 `matched=false`、`verified=false`。

- 完全相同图标的魔灵无法仅凭图像区分，API 会返回同图标分组，并在 `notes` 中提示。
- 没有图标的魔灵不会出现在 `image_index` 中，因此永远无法被图像搜索命中；按名称/ID 查询时返回占位图。
- 如果上传的是包含多个魔灵的大截图，建议先裁剪到目标图标。

---

## 9. Python 3.6 调用示例

```python
import base64
import json
import urllib.request

BASE = "http://127.0.0.1:7799"
TOKEN = "your admin token"  # 启动日志或 t_users 表中的 token


def post_search(payload):
    data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        BASE + "/api/search",
        data=data,
        headers={"Content-Type": "application/json", "X-Auth-Token": TOKEN},
    )
    with urllib.request.urlopen(req, timeout=30) as resp:
        return json.loads(resp.read().decode("utf-8"))


# 名称
print(post_search({"name": "Bastet", "embed_images": "none"})["monster"]["name"])

# ID
print(post_search({"monster_id": 20511})["monster"]["name"])

# 图片
with open("bak/images/20505.png", "rb") as f:
    b64 = base64.b64encode(f.read()).decode("ascii")
result = post_search({"image_base64": b64, "embed_images": "none"})
print(result["monster"]["name"], result["confidence"])
```

---

## 10. 反向代理 / 子路径部署

如果通过 nginx 的 `/swapii/` 暴露服务，推荐配置（`^~` 用来避开全局静态正则 location 的抢占）：

```nginx
location = /swapii {
    return 301 /swapii/;
}

location ^~ /swapii/ {
    # ^~ 必须保留：否则全局静态正则 location（css|js|png|svg 等）会抢走这些请求
    # 末尾的 / 必须保留：去掉 /swapii 前缀后再转发
    proxy_pass http://127.0.0.1:7799/;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    client_max_body_size 32m;
    proxy_read_timeout 60s;
}
```

启动服务：

```bash
./bin/sw-server --port 7799 --base-path /swapii
# 或
SW_BASE_PATH=/swapii ./bin/sw-server
```

此时外部 API 地址为：

```text
http://<host>/swapii/api/search
http://<host>/swapii/api/status
http://<host>/swapii/images/20511.png
```

响应中的 `image_url` / `image.url` 会自动带上 `/swapii` 前缀。服务端同时接受带前缀和不带前缀的路径，因此 nginx 去掉前缀后也能正常工作。

> 若使用独立子域名（例如 `sw.example.com`），root 直接反代即可，不需要 `--base-path`。

## 11. 字段单位速查

| 字段 | 单位 |
|---|---|
| `pick_rate` / `win_rate` / `ban_rate` / `lead_rate`（魔灵统计） | 百分数 0–100 |
| `nightmare_picks[].win_rate` | 小数 0–1 |
| `confidence` | 百分数 0–99.9 |
| `score` | 综合相关分，约 0–1.1 |
| `margin` | 分数差，约 0–0.2 |
| `base_hp` / `base_attack` / `base_defense` / `base_speed` | 整数基础属性值 |
| `crit_rate` | 百分数 0–100 |
| `elapsed_ms` | 毫秒 |

---

## 12. 管理后台 API

管理界面地址：`GET /admin`（`/admin.html` 同页，`/admin/` 301 到 `/admin`）。
所有 `/api/admin/*` 接口需要与公开 API 相同的 token。成功响应使用 `{"ok":true,...}`，业务错误使用 `{"ok":false,"error":"..."}`；token 鉴权失败仍沿用通用 401 错误 `{"matched":false,"error":"unauthorized"}`。 参数校验失败通常为 400，资源不存在为 404，唯一约束/重复组合为 409。

写操作在事务中执行，成功后立即刷新内存目录与图像索引；删除规则、表结构和扩展设计见 [SCHEMA.md](SCHEMA.md)。

### 12.1 端点

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/admin/lookups` | 元素、家族、标签、队长技能、数据快照和统计信息 |
| GET | `/api/admin/monsters?q=&limit=&offset=` | 管理端魔灵列表/搜索（`limit` 最大 5000） |
| POST | `/api/admin/monsters` | 新建魔灵及标签/统计/社区摘要 |
| GET | `/api/admin/monsters/{id}` | 魔灵完整编辑数据（含图标元数据） |
| PUT | `/api/admin/monsters/{id}` | 完整替换魔灵及标签/统计/社区摘要 |
| DELETE | `/api/admin/monsters/{id}` | 删除魔灵，级联删除关联数据 |
| PUT | `/api/admin/monsters/{id}/icon` | 上传/替换主图标（JSON base64） |
| DELETE | `/api/admin/monsters/{id}/icon` | 删除主图标 |
| GET | `/api/admin/nightmare?monster_id={id}` | 当前快照下某魔灵的噩梦对局 |
| POST | `/api/admin/nightmare` | 新建噩梦对局 |
| PUT | `/api/admin/nightmare/{id}` | 更新噩梦对局 |
| DELETE | `/api/admin/nightmare/{id}` | 删除噩梦对局 |
| GET | `/api/admin/tags` | 标签定义及使用数量 |
| POST | `/api/admin/tags` | 新建标签定义 |
| PUT | `/api/admin/tags/{key}` | 更新标签名称/分类/说明/排序（key 不变） |
| DELETE | `/api/admin/tags/{key}` | 删除标签，级联删除魔灵关联 |
| GET | `/api/admin/families` | 家族及使用数量 |
| POST | `/api/admin/families` | 新建家族 |
| PUT | `/api/admin/families/{id}` | 更新家族 |
| DELETE | `/api/admin/families/{id}` | 删除家族，魔灵变为无家族 |

### 12.2 魔灵写入格式

`PUT /api/admin/monsters/{id}` 是**完整替换**，不是局部 PATCH。未传的标签/社区摘要/统计会按空值处理，`stats: null` 会删除当前 PvP 统计。`id` 在 POST 时必填、在 PUT 时取自路径。

```json
{
  "name": "Bastet",
  "element": "water",
  "family_name": "Desert Queen",
  "natural_stars": 5,
  "base_hp": 11850,
  "base_attack": 637,
  "base_defense": 714,
  "base_speed": 101,
  "crit_rate": 15,
  "leader_skill": {"attribute": "HP", "amount": 30, "area": "Arena"},
  "tags": ["speed_lead", "aoe_immunity"],
  "community_summaries": [
    {"top_rune_set": "Violent + Will", "total_builds_analyzed": 497, "is_primary": true}
  ],
  "stats": {
    "pick_count": 310014, "win_count": 160047,
    "ban_count": 43453, "lead_count": 90586,
    "pick_rate": 4.4175, "win_rate": 51.6257,
    "ban_rate": 2.4767, "lead_rate": 29.22
  }
}
```

- `element` 使用元素 key（`water`/`fire`/`wind`/`light`/`dark`）；也可传 `element_id`。
- `family_id` 是内部家族主键；也可以只传 `family_name`，服务会查找或创建对应家族。
- `tags` 中的 key 必须已存在于 `tags` 表；请先通过标签管理接口创建。
- `leader_skill` 为 `null` 或 `{attribute, amount, area}` 组合；服务会复用/创建 `leader_skills` 字典记录。
- `community_summaries` 可以没有或有多条，但最多一条 `is_primary: true`；全部留空会清空社区统计。
- `stats` 为 `null` 时删除当前快照统计。

成功返回 `{"ok":true,"monster":{...}}`，其中包含 `tags`、`community_summaries`、`stats`、`icon` 等编辑数据。

### 12.3 图标上传

`PUT /api/admin/monsters/{id}/icon` 接收 JSON：

```json
{
  "filename": "uploaded.png",
  "image_base64": "data:image/png;base64,iVBORw0KGgo..."
}
```

`image_base64` 也接受不带 data URL 前缀的 base64；支持 PNG/JPEG/WebP/GIF/BMP/TIFF。服务会验证图片、写入 `monster_assets`（文件名固定为 `<monster_id>.<ext>`）、更新 SHA-256 与尺寸，并重建图像匹配索引。响应中的 `monster.icon` 给出新文件名、URL 和元数据。

### 12.4 噩梦、标签、家族写入格式

```json
{"monster_id": 20511, "opponent1_monster_id": 16811, "opponent2_monster_id": 25313,
 "win_rate": 0.4111, "win_total": 273, "pick_total": 664}
```

```json
{"key": "defense_break", "label": "破甲位", "category": "skill",
 "description": "可降低目标防御", "sort_order": 6}
```

```json
{"name": "Hellhound", "external_id": 10600, "notes": "..."}
```

- 噩梦对局使用当前 `is_current=1` 的数据快照；`win_rate` 为 0–1 小数，两个对手不能相同，同一魔灵/对手组合不能重复。
- 标签 key 只允许小写字母、数字、下划线和连字符；名称、家族名和外部 ID 受唯一约束保护。
- 删除家族不会删除魔灵；删除标签会清理关联；删除魔灵会级联清理统计、社区摘要、标签关联、噩梦对局和图标。
