# 魔灵检索 · Summoners War Monster Lookup

> 中文宣传页（GitHub Pages）：<https://sherry0429.github.io/summonerswarwiki/>  
> 在线体验：<https://www.poecurrency.top/swapii/>

> 数据资产说明：`*.json` 与 `*.db` 不纳入 Git 提交（见 [.gitignore](.gitignore)）。本地构建前请保留 `bak/` 中的 JSON 和 `src/db/summonerswar.db`，或直接使用 Release 中的单文件二进制。

一个 Go 服务 + Web 界面，支持用 **名称**、**monster_id** 或 **图片 base64** 检索魔灵，返回：

- SQLite 运行数据库中的魔灵属性、Pick / Win / Ban / Lead 数据、技能标签、家族和噩梦对局组合
- 存在 SQLite `monster_assets` 表中的图标（API 默认直接返回 base64 data URL，包含主魔灵、噩梦对手和候选）
- 所有 `/api/*` 请求需要携带 `t_users` 表中的有效 token
- `/admin` 管理后台：对魔灵、标签、家族、PvP 统计、噩梦对局和图标做增删查改

数据以 SQLite 为唯一事实来源；迁移前的 JSON 与图标源文件都归档在 `bak/`。Web 界面、种子数据库和数据库中的图标通过 `go:embed` 打进同一个可执行文件，发布时仍只需要复制一个二进制文件，不需要安装 Python、Pillow、numpy，也不需要携带静态目录或图标目录。

> 二进制内嵌的是**种子数据库**。首次启动时，如果运行数据库文件不存在，服务会在可写目录创建默认 `./src/db/summonerswar.db` 并把种子数据、图标写入其中；之后 `/admin` 的修改都保存到这个运行数据库。请备份并持久化该数据库文件。

搜索页只有一个搜索输入框和一个搜索按钮；上传图片、粘贴图片或粘贴 base64 都走同一套图像匹配接口。**未进行搜索时结果区完全为空**。右上角「列表」进入独立的魔灵列表页，支持筛选、基础属性排序和每页 10 条的分页；右上角「管理」进入管理后台。

---

## 快速开始

```bash
cd summonerswarwiki
./build.sh                      # 生成内嵌种子数据的单文件 bin/sw-server
./bin/sw-server                 # 默认 http://127.0.0.1:7799/，首次启动初始化运行数据库
./bin/sw-server --port 7799     # 指定端口
./bin/sw-server --host 0.0.0.0  # 允许局域网访问（API 仍需 token）
```

在仓库目录运行时，服务直接使用已提交的 `src/db/summonerswar.db`（种子库）；在仓库外首次运行时，会在当前目录创建 `./src/db/summonerswar.db`。本地后台修改会写入当前使用的运行数据库；生产环境建议用 `--db` 指向独立的数据文件：

```bash
./bin/sw-server --db /var/lib/summonerswarwiki/summonerswar.db
./bin/sw-server --root /opt/sw/data      # 等价于使用 <root>/summonerswar.db
./bin/sw-server --reset-data             # 用内嵌种子覆盖并重建运行数据库（慎用）
```

也支持 `SW_DB_PATH` / `SW_BASE_PATH` 环境变量（与 `--db` / `--base-path` 等价）。

构建需要 Go 1.21+。SQLite 驱动是纯 Go 实现，`build.sh` 使用 `CGO_ENABLED=0`，可以交叉编译出静态单文件：

```bash
GOOS=linux GOARCH=amd64 OUT=bin/sw-server-linux-amd64 ./build.sh
```

服务启动时会从运行数据库读取 admin token 并打印到日志，同时注入到搜索页/列表页/管理后台的 `<meta name="sw-token">` 中；前端请求会自动携带该 token。种子数据中的 token 来自构建时的数据库；运行中的鉴权以运行数据库 `t_users` 表为准（修改该表后无需重启即可生效，注意数据库需要对服务进程可写）。

本地开发时可以用 `./run.sh` 重新构建并启动；服务会按上述规则使用运行数据库，并自动在数据库文件变化后重建内存索引。也可以随时执行 `POST /api/reload`（需 token）立即重建。

> 旧版 Python 后端（`server.py`、`data_store.py`、`matcher.py` 等）仍保留在仓库中供参考和回归测试；它读取新数据库的只读兼容视图，并从 `bak/` 读取归档数据。运行时不再依赖它。若要运行旧版后端：`python3 server.py`；它需要 Python 3.6.8+、Pillow 和 numpy（见 `requirements.txt`）。数据归档/种子脚本 `tools/build_sqlite.py` 也仍然是 Python。

---

## 单文件部署

构建产物只依赖操作系统本身；第一次启动后会创建一个可写运行数据库，因此请给它准备一个持久的可写目录：

```bash
./build.sh
# 将 bin/sw-server 复制到目标服务器，例如 /opt/sw/sw-server
scp bin/sw-server user@example.com:/opt/sw/sw-server
ssh user@example.com 'mkdir -p /var/lib/summonerswarwiki && /opt/sw/sw-server --db /var/lib/summonerswarwiki/summonerswar.db --host 127.0.0.1 --port 7799 --base-path /swapii'
```

建议让 systemd 或类似进程管理器托管二进制，用反向代理对外提供服务；`/api/*` 和 `/api/admin/*` 仍然需要 token，`/admin` 页面会注入同一个 admin token。

**升级**：替换二进制并重启即可，已有运行数据库不会被覆盖。**备份/迁移**：复制运行数据库即可，图标和所有业务数据都在其中。**日常数据维护**：使用 `/admin` 管理后台；只有需要从 `bak/` 归档重新生成种子数据时，才运行 `tools/build_sqlite.py`（可用 `--db` 指向运行数据库，该脚本会重建数据表但保留 `t_users`）。

---

## Nginx 子路径部署（`/swapii`）

如果 nginx 这样写：

```nginx
location /swapii {
    proxy_pass http://127.0.0.1:7799;
}
```

所有请求都会 404。原因有两个：

1. `proxy_pass` 末尾没有斜杠，nginx 会把 `/swapii/api/search` **原样**转发给后端，而后端只认识 `/api/search`。
2. 你的 nginx 里还有一条全局静态正则 location：
   `location ~* \.(css|js|png|svg|...)$ { proxy_pass http://poetemp_backend; }`。
   正则 location 的优先级高于普通前缀 `location /swapii`，所以 `/swapii/static/*.css` 和 `/swapii/images/*.png` 会被抢走并转发到 `poetemp_backend`（8080），返回 `404 page not found`。

因此必须使用 `location ^~ /swapii/`：`^~` 会阻止继续匹配后面的正则 location。

正确配置：

```nginx
location = /swapii {
    return 301 /swapii/;
}

location ^~ /swapii/ {
    # ^~ 必须保留：否则全局静态正则 location（css|js|png|svg 等）会抢走这些请求
    # 末尾的 / 很重要：它会把 /swapii 前缀去掉后再转发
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

同时启动服务时要告诉它外部子路径，这样返回的图片 URL 会带 `/swapii` 前缀：

```bash
./bin/sw-server --port 7799 --base-path /swapii
# 或者
SW_BASE_PATH=/swapii ./bin/sw-server
```

Web 界面的 CSS/JS/API 使用相对路径，会自然解析到 `/swapii/...`；后端同时兼容带前缀与不带前缀的请求。管理后台地址为 `/swapii/admin`。

如果使用独立子域名（例如 `sw.example.com`），直接 root 反代即可，不需要 `--base-path`：

```nginx
server {
    server_name sw.example.com;
    location / {
        proxy_pass http://127.0.0.1:7799;
        proxy_set_header Host $host;
    }
}
```

---

## Web 界面

- 输入名称（如 `Bastet`、`Desert Queen`）或 ID（如 `20511`）后点「搜索」。
- 点击输入框右侧的相机按钮上传图片；也可以直接把图片拖进搜索框，或 `Ctrl/Cmd+V` 粘贴截图。
- 图片搜索会展示最佳匹配、相似度、领先分差，以及最多 8 个候选。
- 结果卡片展示属性、Pick/Win/Ban/Lead 率与样本量、常见符文，以及噩梦对局表。
- 点击噩梦表中的对手头像/名字会直接以该 `monster_id` 再检索。
- 右上角「列表」按钮进入独立的魔灵列表页：仅展示觉醒后形态（觉醒前/觉醒后不会重复出现），显示头像、名称、属性、自然星级、体力/防御/速度/攻击/暴击基础属性，以及根据技能生成的标签（群体清除/群体免疫/体力输出手/攻击输出手/强拆输出手/破甲位/回合外辅助/抢先辅助/控制辅助/忘却/打断辅助/恢复辅助/解除状态）。可按水/火/风/光/暗、三星/四星/五星和标签过滤，也可按名称/家族/标签搜索；基础属性支持升降序排序，每页 10 条并支持翻页/跳页；点击列表项可直接查看详情。
- 没有图标（后续才补图）的魔灵不会被图像搜索命中，界面显示占位图，并提示「不参与图像匹配」。

---

## 管理后台（`/admin`）

- 访问 `http://<host>:7799/admin`（子路径部署时为 `/swapii/admin`）。页面会像搜索页/列表页一样注入 admin token，并自动把它放进 `X-Auth-Token`。
- **魔灵管理**：按名称/ID 搜索分页；新建、编辑、删除魔灵；维护元素、家族、自然星级、基础属性、队长技能、技能标签、社区符文统计和当前 PvP 统计。
- **图标管理**：上传、替换、删除图标；图标内容写入 SQLite 的 `monster_assets`，并立即进入图像匹配索引。没有图标的魔灵仍可按名称/ID 查询，显示占位图。
- **噩梦对局**：为指定魔灵添加/删除/修改对手组合、Win 率、Win 次数和 Pick 次数。
- **标签/家族字典**：增删改查标签定义（key、名称、分类、说明、排序）和家族；删除标签会自动清理魔灵关联，删除家族只会把魔灵设为无家族。
- 所有写入都通过事务执行并立即刷新内存目录/图像索引，无需重启。删除魔灵会级联删除它的标签关联、统计、噩梦对局和图标。
- 管理接口位于 `/api/admin/*`，全部要求与公开 API 相同的 token；具体端点见 [API.md](API.md) 的「管理后台 API」章节。页面本身不额外登录，数据安全完全依赖 token 鉴权，部署时请保护 `/admin` 和 `/api/admin/*`。

数据库结构、约束、索引和扩展方向见 [SCHEMA.md](SCHEMA.md)。

---

## 认证

所有 `/api/*` 请求必须携带 token：

```bash
# 单文件启动日志会打印 admin token
# admin token: <token>

# 如果使用 --root/--db 或手头有数据库文件，也可以直接读取
TOKEN=$(sqlite3 src/db/summonerswar.db "SELECT token FROM t_users WHERE username='admin' ORDER BY id LIMIT 1")

curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/status'
```

首次启动的 admin token 来自内嵌种子数据库；实际鉴权以运行数据库的 `t_users` 表为准。修改运行数据库中的 token 后立即生效（不需要重启）；如果希望新部署也使用新 token，需要更新种子数据库并重新构建二进制。

也支持 `Authorization: Bearer <token>`。缺少 token、token 不存在或已过期时返回 HTTP 401：

```json
{"matched": false, "error": "unauthorized"}
```

`t_users` 表结构：

| 字段 | 说明 |
|---|---|
| `id` | 自增主键 |
| `mac` | 机器 MAC |
| `username` | 用户名（唯一） |
| `token` | 访问 token（唯一） |
| `created_at` | 创建时间（UTC ISO 8601） |
| `expires_at` | 过期时间（UTC ISO 8601） |

`tools/build_sqlite.py` 在种子数据库没有 admin 用户时会插入一条 admin 记录（默认过期时间为 `2099-12-31T23:59:59+00:00`）；已有 `t_users` 会被保留，也可以用 `--token` 指定并更新 admin token。

---

## HTTP API

### 1. 名称搜索

```bash
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/search?name=Bastet' | python3 -m json.tool
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/search?name=Desert%20Queen' | python3 -m json.tool
```

名称匹配顺序：完全匹配 → 前缀匹配 → 包含匹配 → 家族名匹配；同一名称的不同元素（例如 5 个 `Desert Queen`）会全部返回。找不到时会给出相近名称建议。

### 2. ID 搜索

```bash
curl -s -H "X-Auth-Token: $TOKEN" 'http://127.0.0.1:7799/api/search?monster_id=20511' | python3 -m json.tool
```

### 3. 图片搜索（base64）

推荐 POST，避免 URL 长度和 `+` 转义问题：

```bash
IMG=$(base64 -i bak/images/20505.png | tr -d '\n')   # Linux: base64 -w0 bak/images/20505.png
curl -s -X POST 'http://127.0.0.1:7799/api/search' \
  -H "X-Auth-Token: $TOKEN" \
  -H 'Content-Type: application/json' \
  -d "{\"image_base64\":\"$IMG\",\"embed_images\":\"none\"}" | python3 -m json.tool
```

也支持 data URL 前缀：

```json
{"image_base64": "data:image/png;base64,iVBORw0KGgo..."}
```

也支持直接 POST 图片二进制：

```bash
curl -s -X POST 'http://127.0.0.1:7799/api/search' \
  -H "X-Auth-Token: $TOKEN" \
  -H 'Content-Type: image/png' --data-binary @bak/images/20505.png
```

也支持 GET（base64 需 URL 编码）：

```bash
IMG=$(base64 -i bak/images/20505.png | tr -d '\n')
curl -s -H "X-Auth-Token: $TOKEN" --get 'http://127.0.0.1:7799/api/search' \
  --data-urlencode "image_base64=$IMG" --data-urlencode "embed_images=none"
```

### 4. 其他端点

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/search?name=...` | 名称搜索 |
| GET | `/api/search?monster_id=...` | ID 搜索 |
| GET/POST | `/api/search` | 图片 / 名称 / ID 搜索 |
| GET | `/api/monsters` | 完整魔灵列表（筛选/排序/分页） |
| GET | `/api/status` | 索引统计 |
| POST | `/api/reload` | 立即重建索引 |
| GET | `/` | 搜索界面 |
| GET | `/list` | 独立魔灵列表页（每页 10 条） |
| GET | `/images/<id>.<ext>` | 图标；缺图时返回占位 SVG（`X-Placeholder: 1`） |
| GET | `/static/placeholder.svg` | 默认占位图 |

### 5. 参数

| 参数 | 位置 | 说明 |
|---|---|---|
| `name` / `q` / `query` | GET / POST | 名称 |
| `monster_id` / `id` | GET / POST | 魔灵 ID（支持 `#20505`） |
| `image_base64` / `image` / `base64` | GET / POST | 图片 base64 或 data URL |
| `embed_images` | GET / POST | `none` / `primary` / `all`（默认） |
| `nightmare_limit` | GET / POST | 噩梦返回组数，默认 3；`0`/`all` 全部 |
| `top_k` | GET / POST | 图片候选数量，1–20，默认 8 |
| `sort` / `order` | GET `/api/monsters` | 排序字段与方向（`hp`/`defense`/`speed`/`attack`/`crit` 等，`asc`/`desc`） |
| `tag` / `tags` | GET `/api/monsters` | 技能标签过滤（key 或中文标签） |
| `limit` / `offset` | GET `/api/monsters` | 分页参数；列表页固定每页 10 条 |

默认 `all`：主魔灵、噩梦对手、候选的 `image.base64` 和 `image_base64` 都是 data URL，可直接使用。噩梦对局默认只返回前 3 组，`nightmare_limit=0` 返回全部。`primary` 只给主魔灵写 base64；`none` 只给 URL（Web 界面用 `none` 保持响应轻量）。`all` 响应会较大（同一对手图片在多条噩梦记录中会重复）。

### 6. 响应结构（节选）

```json
{
  "matched": true,
  "match_type": "image",
  "confidence": 99.9,
  "score": 1.100001,
  "margin": 0.1262,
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
      "base64": "data:image/png;base64,..."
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
    ],
    "nightmare_available": true
  },
  "image_url": "/images/20511.png",
  "image_base64": "data:image/png;base64,...",
  "nightmare_picks": ["..."],
  "nightmare_available": true,
  "monsters": ["..."],
  "candidates": [
    {
      "monster_id": 20511,
      "display_name": "Bastet",
      "element": "Water",
      "pick_rate": 0.0904,
      "image_url": "/images/20511.png",
      "score": 1.100001,
      "colour_score": 1.0,
      "hash_score": 1.0,
      "same_icon": false,
      "rank": 1
    }
  ],
  "suggestions": [],
  "notes": [],
  "elapsed_ms": 11.2,
  "index": {
    "monsters": 2016,
    "icons": 2016,
    "missing_icons": 0,
    "stats": 993,
    "tagged": 1835,
    "image_index": 2016,
    "duplicate_icon_groups": 8,
    "url_prefix": ""
  }
}
```

> 示例中的 `base64` 用了省略写法；默认 `embed_images=all` 时每个图片对象都会带完整 data URL。若要小响应，可传 `embed_images=none`。

说明：

- `pick_rate` / `win_rate` / `ban_rate` / `lead_rate` 是百分数（0–100）。
- 噩梦条目的 `win_rate` 是 0–1 的小数（与源 JSON 一致），Web 界面会乘 100 显示。
- `monsters` 是完整记录数组；名称搜索命中多个同名魔灵时会有多条。
- 图片搜索返回一条主记录，`candidates` 里是其他候选；完全相同的图标会标记 `same_icon: true`，并在 `notes` 中说明。
- 缺图魔灵：`image.available=false`、`image.url=/static/placeholder.svg`，不会进入图像索引。
- `matched=false` 时仍可能返回候选/建议，便于界面展示。

---

## 图像匹配算法

详细实现与误识别控制见 [IMAGE_MATCHING.md](IMAGE_MATCHING.md)。

目标场景：同一张图标可能来自不同尺寸、不同压缩质量、轻微模糊、带纯色边框或被裁掉一部分的截图。

1. **输入预处理**：EXIF 方向纠正；透明图合成到白底；检测并裁掉四周纯色边框（白/黑/任意纯色，容差 16）。
2. **取景归一化**：取中心正方形，并生成 5 个嵌套中心裁剪：100% / 90% / 80% / 70% / 60%；查询图还会额外保留「去边框整图」和「中心方形」两个候选。
3. **颜色布局指纹**：每个裁剪缩放到 32×32，轻微高斯模糊，转成 `亮度 + (R−G) + ((R+G)/2−B)` 三个通道，整体去均值、除标准差。两个指纹用归一化相关（点积）比较，对亮度/对比度变化不敏感。
4. **感知哈希**：32×32 DCT 的低频 8×8 块（去掉 DC）按中位数二值化，得到 63 bit；对模糊和 JPEG 噪声稳健，但对取景变化敏感，所以只占 10% 权重。
5. **匹配**：查询图的每个候选裁剪 × 图库的每个裁剪，取最大颜色相关；总分 = 颜色相关 + `0.10 ×` 感知哈希相似度。
6. **同图标处理**：对内容完全相同的图标（例如不同形态但共用一张图）建立分组，返回所有同图标名称，并由 Pick 率决定主展示记录。

当前数据集上的抽样精度（`tools/eval_matcher.py`，250 张随机抽样）：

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

Top-1 未命中的情况主要来自数据集中本来就有 **完全相同图标** 的魔灵（例如 Homunculus 的不同形态）；这类查询会返回同图标分组，Top-5 仍然覆盖正确 ID。

---

## 数据与索引

- 运行时只使用 SQLite 运行数据库（`--db` / 默认 `./src/db/summonerswar.db`）。魔灵、家族、元素、队长技能、标签、社区统计、PvP 统计、噩梦对局、图标和 `t_users` 都在其中，不再读取 JSON 或独立的 `images/` 目录。
- 图标以 BLOB 形式存储在 `monster_assets` 表；文件名、MIME、尺寸、字节数、SHA-256 和源文件名都可查询。`/images/<id>.<ext>` 从该表读取。所有界面头像统一使用觉醒后形态，公开列表和搜索只展示觉醒后条目；基础形态记录保留觉醒前图标为 `role='match'` 资产，仅用于兼容和识别觉醒前截图。
- 设计采用规范化表与关联表，并按数据快照组织统计：`monster_profiles`、`families`、`elements`、`leader_skills`、`tags`、`monster_tag_links`、`monster_community_summaries`、`monster_assets`、`data_snapshots`、`monster_stat_rows`、`nightmare_matchups`、`t_users`。完整的表结构、约束、索引、兼容视图和扩展建议见 [SCHEMA.md](SCHEMA.md)。
- 为兼容旧版 Python 服务和旧测试，数据库保留了只读视图 `monsters`、`monster_stats`、`monster_tags`、`nightmare_picks`；Go 管理后台只写规范化基础表。
- `bak/` 保存迁移前的 JSON 和图标归档（`bak/monsters.json`、`bak/monsters/`、`bak/nightmare/`、`bak/images/` 等）。`tools/build_sqlite.py` 可以只根据归档重建种子数据库，创建完整 schema、索引、兼容视图和图标 BLOB，并保留已有的 `t_users`；它是种子/重置工具，不是日常维护入口。
- 业务数据 JSON 已全部移入 `bak/`；仅测试夹具清单（`tests/fixtures/*/manifest.json`）和工作区元数据（`.dsh-cloud.json`）保留原位，它们不是运行时数据。
- 种子数据库嵌入二进制。首次运行会复制出运行数据库；管理员在 `/admin` 的修改写入运行数据库，服务会检测数据库文件变化并自动重建内存索引，也可以 `POST /api/reload` 立即重建。
- 没有图标的魔灵仍可按名称/ID 查询，返回占位图；但它们不会出现在图像匹配索引中。

数据维护方式：

1. **日常维护**：使用 `/admin` 增删查改，修改立即生效并持久化到运行数据库。
2. **备份/迁移**：复制运行数据库即可（图标也在其中）。
3. **从归档重置/生成新种子**：`python3 tools/build_sqlite.py --db src/db/summonerswar.db` 会按 `bak/` 重建数据表并保留已有用户；随后 `./build.sh` 会把该数据库嵌入新的二进制。**注意这会丢弃运行数据库里不在 bak 中的后台修改。**
4. **发布升级**：替换二进制并重启不会覆盖已有运行数据库；需要更新种子时才重新构建二进制。

---

## 测试与评测

Go 后端（当前实现）：

```bash
go test ./...
```

覆盖内嵌种子与运行数据库初始化、token 鉴权、公开的名称/ID/列表/图片 API、管理后台的魔灵/标签/家族/统计/噩梦/图标 CRUD、子路径部署、PvP 头像格识别和 Pillow 生成的图片退化样例（fixtures 在 `tests/fixtures/tiles/` 与 `tests/fixtures/matcher/`）。

旧版 Python 测试通过数据库兼容视图和 `bak/` 归档运行，用于回归对照。

旧版 Python 后端和精度评测脚本：

```bash
PYTHON=/path/to/python3  # 需要 Pillow 和 numpy
"$PYTHON" -m unittest discover -s tests -v
"$PYTHON" tools/eval_matcher.py
"$PYTHON" tools/eval_tiles.py
```

- `tests/test_matcher.py`：缩放、模糊、JPEG、裁剪、边框、组合退化、同图标分组、非魔灵图片拒绝。
- `tests/test_tile_match.py`：真实 PvP 头像格（星级/等级/边框遮罩）检测与校验回归，fixtures 在 `tests/fixtures/tiles/`。
- `tests/test_api.py`：名称/ID/图片 base64/原始图片 POST、噩梦补全、占位图、同图标提示、错误输入。
- `tests/test_base_path.py`：nginx 子路径部署、带/不带前缀的 API、相对静态资源、`/swapii` 跳转。

---

## 目录

```
go.mod / go.sum        Go 模块配置
src/main.go            命令行入口、运行数据库初始化、HTTP 服务启动
src/embed.go           go:embed：web/、db/summonerswar.db（种子库，含图标）
src/internal/          Go 业务实现（server/store/auth/matcher/imgutil/db）
src/web/               Web 界面与管理后台（admin.html / admin.js / admin.css 等）
src/db/summonerswar.db 规范化种子数据库（魔灵数据、图标、admin 用户）
src/conf/              nginx 配置（nginx.conf、nginx-swapii-location.conf）
build.sh               构建单文件二进制（CGO_ENABLED=0）
run.sh                 本地开发：构建并启动单文件服务
bak/                   归档的原始 JSON、nightmare/、images/、analysis/
tests/                 单元/接口/浏览器级管理后台测试
tests/fixtures/matcher/ Pillow 生成的退化图片样例
server.py              [旧版] HTTP 服务 + API 路由 + token 鉴权
sqlite_store.py        [旧版] SQLite 数据读取
auth.py                [旧版] t_users token 校验
data_store.py          [旧版] JSON 数据合并/兼容、名称/ID/图片检索
matcher.py             [旧版] 图像指纹与匹配
tools/build_sqlite.py  从 bak 归档重建种子数据库（保留 t_users，创建兼容视图）
tools/eval_matcher.py  精度评测
tools/fetch_base_stats.py 从 Swarfarm 生成基础属性补充数据（输出到 bak）
tools/build_monster_tags.py 从 Swarfarm 技能数据生成标签（输出到 bak）
fetch_nightmare.js     采集噩梦/图标的归档工具（输出到 bak）
fetch_top_monsters.py  swlens 统计抓取脚本（输出到 bak）
SCHEMA.md              数据库表结构、约束、兼容视图与扩展设计
IMAGE_MATCHING.md      图片匹配原理、结构校验与误识别控制说明
docs/                  GitHub Pages 宣传站点（介绍、功能、RTA Helper API、APK 进度）
```


---

## 限制

- 服务默认绑定 `127.0.0.1`；`/api/*` 需要 token，但静态页面和图片不需要 token。如果改成 `0.0.0.0`，仍建议只在可信网络使用。
- 请求体上限 32 MB；图片像素上限 4000 万。
- 二进制内嵌的种子数据库、前端资源和默认 admin token 在构建时固定；日常业务数据通过 `/admin` 写入可写运行数据库，修改后无需重建。升级二进制不会覆盖已有运行数据库。
- 运行数据库必须放在服务进程可写且持久化的目录；图标也保存在数据库中，备份/迁移时请复制该数据库。
- 改动前端文件或需要更新新部署使用的默认种子数据时，仍然需要重新执行 `./build.sh`。
- 完全相同的图标无法仅凭图像区分，API 会返回同图标分组而不是武断选一个。
- 图像匹配针对「单张魔灵图标」；如果上传的是包含多个魔灵的大截图，建议先裁剪到目标图标。

## About this project

summonerswarwiki is a 云·大肥鱼工作区 (cloud workspace) managed as a Git repository by the workspace-calendar plugin. Each task is a branch; the plugin provides a calendar for browsing workspace lifetimes and a GIT map for cloud-repository status.

## Branch goal

## Cloud workspace

This workspace is a 云·大肥鱼工作区 managed by the workspace-calendar plugin. The plugin tracks it in the calendar and keeps its repository synchronized with the configured cloud remote. The `.dsh-cloud.json` marker identifies repositories created or adopted by the plugin.
