# 魔灵图鉴 · Summoners War Wiki

> 国内唯一中文魔灵召唤 Wiki · 图像搜索 · 文字搜索 · RTA Helper API

- 在线体验：<https://www.poecurrency.top/swapii/>
- 宣传页：<https://sherry0429.github.io/summonerswarwiki/>
- 项目仓库：<https://github.com/sherry0429/summonerswarwiki>
- 完整 API 参考：[API.md](API.md)

> 本仓库只开源代码，不包含 JSON 数据与数据库资产。`*.json` 和 `*.db` 已通过 [.gitignore](.gitignore) 排除；发布版二进制另行打包数据与图标。

## 如何发起一次 Web API 查询

服务默认监听 `http://127.0.0.1:7799`；部署后请把下面的 `BASE_URL` 替换为实际地址，例如 `https://summonerswarwiki.top:8443/swapii`。

### 1. 准备访问 Token

所有 `/api/*` 请求都需要携带访问 token。token 来自运行数据库的 `t_users` 表，也会打印在服务启动日志中。

```bash
BASE_URL="http://127.0.0.1:7799"
TOKEN="<从启动日志或管理员处获取的 token>"
```

如果手头有运行数据库，也可以直接读取：

```bash
TOKEN=$(sqlite3 src/db/summonerswar.db \
  "SELECT token FROM t_users WHERE username='admin' ORDER BY id LIMIT 1")
```

认证请求头使用以下任意一种：

```http
X-Auth-Token: <TOKEN>
```

```http
Authorization: Bearer <TOKEN>
```

### 2. 按名称或 ID 查询

按名称查询（示例：Bastet）：

```bash
curl -sS \
  -H "X-Auth-Token: $TOKEN" \
  "$BASE_URL/api/search?name=Bastet&embed_images=none"
```

按 `monster_id` 查询（示例：20511）：

```bash
curl -sS \
  -H "X-Auth-Token: $TOKEN" \
  "$BASE_URL/api/search?monster_id=20511&embed_images=none"
```

### 3. 用图片查询魔灵 / RTA Helper API

上传图片或 base64 后，接口返回匹配的魔灵、技能标签与对局数据。RTA 场景中可以把玩家点击或截取的魔灵头像发给这个接口，再读取返回的 `monster.tags` 获取中文标签。

使用 JSON 传入 base64：

```bash
IMG=$(base64 -i icon.png | tr -d '\n')

curl -sS -X POST "$BASE_URL/api/search" \
  -H "X-Auth-Token: $TOKEN" \
  -H "Content-Type: application/json" \
  -d "{\"image_base64\":\"$IMG\",\"embed_images\":\"none\"}"
```

也可以直接上传原始图片：

```bash
curl -sS -X POST "$BASE_URL/api/search" \
  -H "X-Auth-Token: $TOKEN" \
  -H "Content-Type: image/png" \
  --data-binary @icon.png
```

### 4. 返回结果示例

```json
{
  "matched": true,
  "match_type": "image",
  "monster": {
    "monster_id": 17415,
    "name": "Rahul",
    "display_name": "Rahul",
    "element": "Dark",
    "family_name": "Beast Monk",
    "tags": [
      { "key": "aoe_strip", "label": "群体清除" },
      { "key": "hp_damage", "label": "体力输出手" }
    ],
    "image_url": "/images/17415.png"
  }
}
```

常用参数：

| 参数 | 说明 |
|---|---|
| `name` / `q` | 按名称、家族或标签关键词搜索 |
| `monster_id` | 按魔灵 ID 搜索，支持 `#20511` |
| `image_base64` | 图片 base64 或 data URL，用于图片搜索 |
| `embed_images` | `none` / `primary` / `all`，控制是否返回 base64 图片 |
| `top_k` | 图片搜索候选数量，1–20，默认 8 |
| `nightmare_limit` | 噩梦对局返回条数，默认 3；`0` 返回全部 |

## 相关文档

- [API.md](API.md)：完整接口、字段、错误码与管理后台接口
- [IMAGE_MATCHING.md](IMAGE_MATCHING.md)：图像搜索与误识别控制说明
- [SCHEMA.md](SCHEMA.md)：数据库结构与扩展设计
- [apk-src/README.md](apk-src/README.md)：Android 悬浮识图 APK 的安装、授权与构建说明
- [docs/](docs/)：GitHub Pages 宣传站点

## 部署为开机自启服务

需要 systemd 与 root 权限：

```bash
sudo ./deploy/regis_as_service      # 注册并启用开机自启，未运行时启动一次
sudo ./deploy/remove_from_service   # 停止并移除开机自启服务
```
