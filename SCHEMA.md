# 数据库设计说明

本文档描述当前 SQLite 运行数据库的结构、约束、读写边界和后续扩展方向。实际建表脚本在 [`tools/build_sqlite.py`](tools/build_sqlite.py)；运行时读写代码在 [`src/internal/store/store.go`](src/internal/store/store.go)、[`src/internal/store/admin.go`](src/internal/store/admin.go) 和 [`src/internal/server/admin.go`](src/internal/server/admin.go)。

## 1. 设计目标

- **单一事实来源**：魔灵、属性、统计、标签、噩梦对局和图标统一由 SQLite 维护；运行时不再依赖 `monsters.json`、`nightmare/*.json` 或 `images/` 目录。
- **关系模型而不是 JSON 镜像**：家族、元素、队长技能、标签、图标等被拆成可复用实体和关联表，避免在魔灵记录里重复存字符串。
- **数据可演进**：PvP 统计和噩梦对局按数据快照组织，图标按资产角色组织，标签按定义与关联分离，便于以后加入赛季、多个图标角色、技能详情、本地化等需求。
- **管理后台可写、旧接口可读**：新的 Go 管理 API 对规范化表做事务性增删查改；旧版 Python 服务保留只读兼容视图，不会破坏现有 `/api/*` 响应。
- **可校验**：外键、唯一约束、CHECK 和部分唯一索引共同保证删除/更新不会留下悬空引用。

## 2. 实体关系概览

```text
elements ──< monster_profiles >── families
                   │  │
                   │  ├──< monster_assets
                   │  ├──< monster_community_summaries
                   │  ├──< monster_tag_links >── tags
                   │  ├──< monster_stat_rows >── data_snapshots
                   │  └──< nightmare_matchups >── data_snapshots
                   │            ├── opponent1_monster_id -> monster_profiles
                   │            └── opponent2_monster_id -> monster_profiles
                   └── leader_skills

t_users         访问 token（运行时鉴权）
app_meta        数据库 schema/种子版本信息
```

## 3. 规范化表

### 3.1 基础实体

| 表 | 用途 | 关键约束 |
|---|---|---|
| `elements` | 水/火/风/光/暗等元素字典 | `key`、`name` 唯一 |
| `families` | 家族字典 | `name` 大小写不敏感唯一；`external_id` 唯一 |
| `leader_skills` | 队长技能组合字典 | `(attribute, amount, area)` 组合唯一（用 NULL 安全的表达式唯一索引） |
| `tags` | 技能标签定义（key、展示名、分类、说明、排序） | `key` 主键；`label` 唯一 |

这些表使管理员可以独立维护引用数据。魔灵只引用内部主键，不再把家族名、元素名、标签名重复写进每条魔灵记录。

### 3.2 `monster_profiles`

存储魔灵身份和固有能力：

- `id`：游戏魔灵 ID，主键
- `name`、`element_id`、`family_id`、`natural_stars`
- `base_hp`、`base_attack`、`base_defense`、`base_speed`、`crit_rate`
- `leader_skill_id`
- `created_at`、`updated_at`

约束和索引：

- 外键指向 `elements`、`families`、`leader_skills`
- 数值 CHECK（星级 1–6、暴击 0–100、基础属性非负）
- 名称、元素、家族、星级索引支撑列表和搜索

### 3.3 `monster_assets`

图标和其他媒体资产统一存为 BLOB，而不是依赖部署目录中的文件：

- `monster_id` → `monster_profiles(id)`，`ON DELETE CASCADE`
- `role`：`icon` 为界面展示的魔灵头像（觉醒前形态的记录也统一使用觉醒后头像）；`match` 保存觉醒前的原始头像，仅用于图像匹配；后续可继续扩展 `card` / `art`
- `filename`：全局唯一，例如 `20511.png`；Web `/images/<filename>` 直接按此字段读取
- `source_filename`：源数据中的图标文件名，保留给 API 的 `image_filename` 字段
- `mime`、`width`、`height`、`byte_size`、`sha256`
- `data`：原始图片字节（BLOB）
- `is_primary`、`sort_order`

约束：

- `filename` 全局唯一
- 每个魔灵最多一个 `role='icon' AND is_primary=1` 的图标（部分唯一索引）
- 基础形态（ID 以 01–05 结尾）若有对应觉醒形态（ID 以 11–15 结尾），其 `icon` 使用觉醒后头像，觉醒前头像另存为 `role='match'`，使上传的觉醒前图标仍可被识别
- 公开列表、名称/图片搜索只返回觉醒后条目；基础形态记录保留在数据库中用于兼容历史引用和图片识别，传入觉醒前 `monster_id` 会解析到对应觉醒形态
- 文件内容校验、尺寸上限和上传解析在写入前由 Go 的图片解码器完成

### 3.4 标签关联

`monster_tag_links(monster_id, tag_key)` 是魔灵与标签的多对多关联表：

- 联合主键 `(monster_id, tag_key)`
- 两侧外键均 `ON DELETE CASCADE`

删除标签会自动清理关联；删除魔灵会清理其全部标签关联。

### 3.5 社区符文统计

`monster_community_summaries` 保存社区构筑摘要：

- `monster_id`、`top_rune_set`、`total_builds_analyzed`
- `is_primary`：每个魔灵最多一条主记录（部分唯一索引）
- `source`、`created_at`、`updated_at`

当前源数据每个魔灵只有一条摘要；表结构允许多条统计维度，旧版兼容视图只读取主记录。

### 3.6 数据快照、PvP 统计与噩梦对局

`data_snapshots` 表示一批统计数据的版本/周期；当前种子数据创建 `slug='current'` 的记录。

`monster_stat_rows`：

- 主键 `(snapshot_id, monster_id)`
- Pick / Win / Ban / Lead 次数和百分比
- 指向快照和魔灵的级联外键

`nightmare_matchups`：

- 主键自增 `id`
- `snapshot_id`、`monster_id`、`opponent1_monster_id`、`opponent2_monster_id`
- 胜率、样本数和 Pick 数
- 唯一约束 `(snapshot_id, monster_id, opponent1_monster_id, opponent2_monster_id)`
- 检查两个对手不是同一只魔灵
- 对手和主体都是指向 `monster_profiles` 的外键；删除魔灵时相关对局级联删除

这样以后可以增加 `s39`、`s40` 等赛季快照，而不需要复制整套魔灵资料。当前公开接口只读取 `is_current=1` 的快照。

### 3.7 用户与元数据

- `t_users`：访问 token，字段与现有 API 鉴权一致
- `app_meta`：`schema_version`、种子来源、导入时间等元信息
- `PRAGMA user_version` 也标记 schema 版本，服务启动时不兼容会拒绝启动

## 4. 兼容视图

旧版 Python 实现（以及旧测试）使用旧表名查询只读数据。为兼容而创建的视图：

| 视图 | 来源 |
|---|---|
| `monsters` | `monster_profiles` + 元素/家族/队长技能/主摘要/主图标源文件名 |
| `monster_stats` | `monster_stat_rows` 中当前快照 |
| `monster_tags` | `monster_tag_links` 的 `tag_key AS tag` |
| `nightmare_picks` | `nightmare_matchups` 中当前快照 |

这些视图不参与写入，Go 管理 API 永远写规范化基础表。旧版 Python 服务只读运行时数据库，因此可以继续工作；新功能只在新 Go 服务和后台中提供。

## 5. 种子与运行数据库

发布二进制内嵌的是一个**种子数据库**。首次运行时：

1. 如果目标路径不存在，从内嵌种子复制出可写运行数据库（默认 `./src/db/summonerswar.db`，可用 `--db` / `--root` 指定）。
2. 服务打开运行数据库并对 `monster_assets`、`monster_profiles` 等表建立内存索引。
3. `/admin` 的所有写入都进入这个运行数据库；重启后继续保留。

`bak/` 中的 JSON 和图标是迁移前的归档数据；`tools/build_sqlite.py` 可以从归档重新生成种子数据库（会重建数据表，但保留已有 `t_users`）。正常运行期间不需要执行该脚本。

## 6. 扩展方向

- **赛季/版本**：继续使用 `data_snapshots` 增加多个统计周期，公开接口可选择当前快照，后续可增加按快照查询参数。
- **技能与来源**：`tags` 目前是技能派生标签，后续可加入 `skills`、`monster_skills`、`skill_tags`，标签定义仍可复用。
- **多种图标/立绘**：`monster_assets.role` 预留了角色字段，可加入卡面、立绘、觉醒形态等资产而不改魔灵表。
- **多形态/觉醒**：当前每个魔灵 ID 对应一条 `monster_profiles`；若同一图鉴条目需要多个形态，可增加 `monster_forms` 并让资产/技能引用具体形态。
- **本地化**：可增加本地化表和按 locale 的展示字段，当前 `elements.name`、`tags.label` 等保留展示名称。
- **审计**：当前写入时间字段已具备，后续可加入 `audit_log` 记录管理员操作。

## 7. 写入与删除规则

- 所有管理写入在事务中执行；外键开启。
- 删除魔灵会级联删除标签关联、社区统计、PvP 统计、噩梦对局和图标。
- 删除家族会把引用它的魔灵设为无家族（`ON DELETE SET NULL`）。
- 删除标签会级联清理魔灵标签关联。
- 图标和魔灵资料更新后立即触发内存目录/图像索引重建，公开 API 无需重启。
