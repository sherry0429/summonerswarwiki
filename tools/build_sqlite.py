#!/usr/bin/env python3
"""Build the normalized SQLite database from the archived JSON/icon data.

The JSON files under ``bak/`` are an archive/source snapshot.  At runtime the
Go server uses SQLite as the source of truth and the admin UI performs CRUD.
This script is used to bootstrap or reset the database from the archive; it
also creates read-only compatibility views so the legacy Python server and
tests keep working against the normalized schema.

Run after rotating/archiving source data:
    python3 tools/build_sqlite.py

The admin token is preserved when an existing t_users table is present.
"""

import argparse
import hashlib
import json
import secrets
import sqlite3
import struct
import sys
import time
import uuid
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DATA_DIR = ROOT / "bak" if (ROOT / "bak").is_dir() else ROOT
DEFAULT_DB = ROOT / "src" / "db" / "summonerswar.db"
SCHEMA_VERSION = 1

TAG_LABELS = [
    ("aoe_strip", "群体清除"),
    ("aoe_immunity", "群体免疫"),
    ("hp_damage", "体力输出手"),
    ("atk_damage", "攻击输出手"),
    ("breaker", "强拆输出手"),
    ("defense_break", "破甲位"),
    ("offturn_support", "回合外辅助"),
    ("speed_lead", "抢先辅助"),
    ("control", "控制辅助"),
    ("oblivion", "忘却"),
    ("interrupt", "打断辅助"),
    ("healer", "恢复辅助"),
    ("cleanse", "解除状态"),
]

ELEMENTS = [
    ("water", "Water", 1),
    ("fire", "Fire", 2),
    ("wind", "Wind", 3),
    ("light", "Light", 4),
    ("dark", "Dark", 5),
]

IMAGE_EXTS = (".png", ".webp", ".jpg", ".jpeg")
MIME_TYPES = {
    ".png": "image/png",
    ".webp": "image/webp",
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
}


def utc_now():
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat()


def machine_mac():
    node = uuid.getnode()
    return ":".join(f"{(node >> shift) & 0xff:02x}" for shift in range(0, 48, 8))


def int_or_none(value):
    try:
        return int(value)
    except (TypeError, ValueError):
        return None


def float_or_none(value):
    try:
        out = float(value)
    except (TypeError, ValueError):
        return None
    if out != out or out in (float("inf"), float("-inf")):
        return None
    return out


def load_json(path):
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except Exception as exc:
        print(f"warning: cannot read {path}: {exc}", file=sys.stderr)
        return None


def unwrap_list(data):
    if isinstance(data, dict):
        for key in ("data", "result", "rows", "monsters", "items"):
            if isinstance(data.get(key), list):
                return data[key]
    return data if isinstance(data, list) else []


def load_metadata():
    """Merge the archived monster chunks with the legacy base file.

    Chunks win over monsters.json, matching the previous build behavior.
    """
    merged = {}
    files = sorted((DATA_DIR / "monsters").glob("*.json"))
    base = DATA_DIR / "monsters.json"
    if base.is_file():
        files.append(base)
    chunks = [p for p in files if p.name != "monsters.json"]
    bases = [p for p in files if p.name == "monsters.json"]
    for path in chunks + bases:
        data = load_json(path)
        if data is None:
            continue
        data = unwrap_list(data)
        for raw in data:
            if not isinstance(raw, dict):
                continue
            mid = int_or_none(raw.get("id", raw.get("monster_id")))
            if mid is None:
                continue
            if mid in merged and path.name != "monsters.json":
                merged[mid] = raw
            elif mid not in merged:
                merged[mid] = raw
    return merged


def load_base_stats():
    data = load_json(DATA_DIR / "monster_base_stats.json")
    out = {}
    for raw in unwrap_list(data):
        if not isinstance(raw, dict):
            continue
        mid = int_or_none(raw.get("id", raw.get("monster_id")))
        if mid is not None:
            out[mid] = raw
    return out


def load_tags():
    data = load_json(DATA_DIR / "monster_tags.json")
    out = {}
    for raw in unwrap_list(data):
        if not isinstance(raw, dict):
            continue
        mid = int_or_none(raw.get("id", raw.get("monster_id")))
        tags = raw.get("tags") or []
        if mid is not None and isinstance(tags, list):
            out[mid] = [str(tag) for tag in tags if isinstance(tag, str)]
    return out


def load_stats():
    data = load_json(DATA_DIR / "get_top_monsters_by_stat.json")
    stats = {}
    for raw in unwrap_list(data):
        if not isinstance(raw, dict):
            continue
        mid = int_or_none(raw.get("monster_id", raw.get("id")))
        if mid is None:
            continue
        old = stats.get(mid)
        if old is not None and (float_or_none(raw.get("pick_count")) or 0) <= (
            float_or_none(old.get("pick_count")) or 0
        ):
            continue
        stats[mid] = raw
    return stats


def load_nightmare():
    rows = []
    for path in sorted((DATA_DIR / "nightmare").glob("nightmare_*.json")):
        stem = path.stem[len("nightmare_") :]
        if not stem.isdigit():
            continue
        monster_id = int(stem)
        data = load_json(path)
        for entry in unwrap_list(data):
            if not isinstance(entry, dict):
                continue
            opponent1 = int_or_none(entry.get("opponent1_monster_id"))
            opponent2 = int_or_none(entry.get("opponent2_monster_id"))
            if opponent1 is None or opponent2 is None:
                continue
            rows.append(
                (
                    monster_id,
                    opponent1,
                    opponent2,
                    float_or_none(entry.get("win_rate")),
                    int_or_none(entry.get("win_total")),
                    int_or_none(entry.get("pick_total")),
                )
            )
    return rows


def image_dimensions(data):
    if len(data) >= 24 and data[:8] == b"\x89PNG\r\n\x1a\n" and data[12:16] == b"IHDR":
        return struct.unpack(">I", data[16:20])[0], struct.unpack(">I", data[20:24])[0]
    try:
        from PIL import Image
        import io

        with Image.open(io.BytesIO(data)) as image:
            return image.size
    except Exception:
        return None, None


def scan_images():
    images = {}
    directory = DATA_DIR / "images"
    if not directory.is_dir():
        return images
    for path in directory.iterdir():
        if not path.is_file():
            continue
        stem = path.stem
        if not stem.isdigit():
            continue
        ext = path.suffix.lower()
        if ext not in IMAGE_EXTS:
            continue
        mid = int(stem)
        old = images.get(mid)
        if old is None or IMAGE_EXTS.index(ext) < IMAGE_EXTS.index(old.suffix.lower()):
            images[mid] = path
    return images


def awakened_pairs(metadata):
    """Map base-form monster ids (…01–…05) to their awakened ids (…11–…15)."""
    groups = {}
    for mid, raw in metadata.items():
        family = str(raw.get("family_name") or "").strip().casefold()
        element = str(raw.get("element") or "").strip().lower()
        if family and element:
            groups.setdefault((family, element), set()).add(mid)
    pairs = {}
    for ids in groups.values():
        for mid in ids:
            if 1 <= mid % 100 <= 5 and (mid + 10) in ids:
                pairs[mid] = mid + 10
    return pairs


def normalize_awakened_forms(metadata):
    """Use the awakened name/icon as the canonical identity of a base monster.

    The archived catalogue contains both pre-awakening and awakened entries for
    the same family/element.  The API exposes those entries as the same
    character, so base entries adopt the awakened name and avatar; the original
    pre-awakening image is kept as a ``match`` asset for image recognition.
    """
    original_filenames = {
        mid: raw.get("image_filename") for mid, raw in metadata.items()
    }
    pairs = awakened_pairs(metadata)
    for base_id, awakened_id in pairs.items():
        base = metadata[base_id]
        awakened = metadata[awakened_id]
        base["name"] = awakened.get("name", base.get("name"))
        base["image_filename"] = awakened.get(
            "image_filename", base.get("image_filename")
        )
    return pairs, original_filenames


SCHEMA_SQL = """
CREATE TABLE app_meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE elements (
    id INTEGER PRIMARY KEY,
    key TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE families (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE COLLATE NOCASE,
    external_id INTEGER UNIQUE,
    notes TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE leader_skills (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    attribute TEXT,
    amount INTEGER,
    area TEXT,
    notes TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE UNIQUE INDEX leader_skills_identity ON leader_skills(
    COALESCE(attribute, ''),
    COALESCE(amount, -2147483648),
    COALESCE(area, '')
);

CREATE TABLE monster_profiles (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL COLLATE NOCASE,
    element_id INTEGER NOT NULL REFERENCES elements(id) ON DELETE RESTRICT,
    family_id INTEGER REFERENCES families(id) ON DELETE SET NULL,
    natural_stars INTEGER CHECK (natural_stars IS NULL OR natural_stars BETWEEN 1 AND 6),
    base_hp INTEGER CHECK (base_hp IS NULL OR base_hp >= 0),
    base_attack INTEGER CHECK (base_attack IS NULL OR base_attack >= 0),
    base_defense INTEGER CHECK (base_defense IS NULL OR base_defense >= 0),
    base_speed INTEGER CHECK (base_speed IS NULL OR base_speed >= 0),
    crit_rate INTEGER CHECK (crit_rate IS NULL OR (crit_rate BETWEEN 0 AND 100)),
    leader_skill_id INTEGER REFERENCES leader_skills(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX monster_profiles_name ON monster_profiles(name COLLATE NOCASE);
CREATE INDEX monster_profiles_element ON monster_profiles(element_id);
CREATE INDEX monster_profiles_family ON monster_profiles(family_id);
CREATE INDEX monster_profiles_stars ON monster_profiles(natural_stars);

CREATE TABLE monster_assets (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    monster_id INTEGER NOT NULL REFERENCES monster_profiles(id) ON DELETE CASCADE,
    role TEXT NOT NULL DEFAULT 'icon',
    filename TEXT NOT NULL UNIQUE,
    source_filename TEXT,
    mime TEXT NOT NULL,
    width INTEGER,
    height INTEGER,
    byte_size INTEGER NOT NULL CHECK (byte_size >= 0),
    sha256 TEXT NOT NULL,
    data BLOB NOT NULL,
    is_primary INTEGER NOT NULL DEFAULT 0 CHECK (is_primary IN (0, 1)),
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE UNIQUE INDEX monster_assets_one_primary_icon
    ON monster_assets(monster_id) WHERE role = 'icon' AND is_primary = 1;
CREATE INDEX monster_assets_monster ON monster_assets(monster_id);

CREATE TABLE tags (
    key TEXT PRIMARY KEY,
    label TEXT NOT NULL UNIQUE,
    category TEXT,
    description TEXT,
    sort_order INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE monster_tag_links (
    monster_id INTEGER NOT NULL REFERENCES monster_profiles(id) ON DELETE CASCADE,
    tag_key TEXT NOT NULL REFERENCES tags(key) ON DELETE CASCADE,
    PRIMARY KEY (monster_id, tag_key)
);
CREATE INDEX monster_tag_links_tag ON monster_tag_links(tag_key);

CREATE TABLE monster_community_summaries (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    monster_id INTEGER NOT NULL REFERENCES monster_profiles(id) ON DELETE CASCADE,
    top_rune_set TEXT,
    total_builds_analyzed INTEGER NOT NULL DEFAULT 0 CHECK (total_builds_analyzed >= 0),
    is_primary INTEGER NOT NULL DEFAULT 1 CHECK (is_primary IN (0, 1)),
    source TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE INDEX monster_community_summaries_monster
    ON monster_community_summaries(monster_id);
CREATE UNIQUE INDEX monster_community_summaries_one_primary
    ON monster_community_summaries(monster_id) WHERE is_primary = 1;

CREATE TABLE data_snapshots (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    slug TEXT NOT NULL UNIQUE,
    label TEXT NOT NULL,
    source TEXT,
    captured_at TEXT,
    is_current INTEGER NOT NULL DEFAULT 0 CHECK (is_current IN (0, 1)),
    notes TEXT,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    updated_at TEXT NOT NULL DEFAULT (datetime('now'))
);
CREATE UNIQUE INDEX data_snapshots_one_current
    ON data_snapshots(is_current) WHERE is_current = 1;

CREATE TABLE monster_stat_rows (
    snapshot_id INTEGER NOT NULL REFERENCES data_snapshots(id) ON DELETE CASCADE,
    monster_id INTEGER NOT NULL REFERENCES monster_profiles(id) ON DELETE CASCADE,
    pick_count INTEGER,
    win_count INTEGER,
    ban_count INTEGER,
    lead_count INTEGER,
    pick_rate REAL,
    win_rate REAL,
    ban_rate REAL,
    lead_rate REAL,
    updated_at TEXT NOT NULL DEFAULT (datetime('now')),
    PRIMARY KEY (snapshot_id, monster_id)
);
CREATE INDEX monster_stat_rows_monster ON monster_stat_rows(monster_id);

CREATE TABLE nightmare_matchups (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    snapshot_id INTEGER NOT NULL REFERENCES data_snapshots(id) ON DELETE CASCADE,
    monster_id INTEGER NOT NULL REFERENCES monster_profiles(id) ON DELETE CASCADE,
    opponent1_monster_id INTEGER NOT NULL REFERENCES monster_profiles(id) ON DELETE CASCADE,
    opponent2_monster_id INTEGER NOT NULL REFERENCES monster_profiles(id) ON DELETE CASCADE,
    win_rate REAL,
    win_total INTEGER,
    pick_total INTEGER,
    updated_at TEXT NOT NULL DEFAULT (datetime('now')),
    UNIQUE (snapshot_id, monster_id, opponent1_monster_id, opponent2_monster_id),
    CHECK (opponent1_monster_id <> opponent2_monster_id)
);
CREATE INDEX nightmare_matchups_monster ON nightmare_matchups(monster_id);
CREATE INDEX nightmare_matchups_opponents
    ON nightmare_matchups(opponent1_monster_id, opponent2_monster_id);

CREATE TABLE IF NOT EXISTS t_users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    mac TEXT NOT NULL,
    username TEXT NOT NULL UNIQUE,
    token TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    expires_at TEXT NOT NULL
);
"""

VIEW_SQL = """
CREATE VIEW monsters AS
SELECT p.id,
       p.name,
       e.name AS element,
       f.name AS family_name,
       f.external_id AS family_id,
       p.natural_stars,
       (SELECT a.source_filename FROM monster_assets a
         WHERE a.monster_id = p.id AND a.role = 'icon' AND a.is_primary = 1
         LIMIT 1) AS image_filename,
       p.base_hp, p.base_attack, p.base_defense, p.base_speed, p.crit_rate,
       ls.attribute AS leader_skill_attribute,
       ls.amount AS leader_skill_amount,
       ls.area AS leader_skill_area,
       cs.top_rune_set AS community_rune_set,
       cs.total_builds_analyzed AS community_builds
FROM monster_profiles p
JOIN elements e ON e.id = p.element_id
LEFT JOIN families f ON f.id = p.family_id
LEFT JOIN leader_skills ls ON ls.id = p.leader_skill_id
LEFT JOIN monster_community_summaries cs ON cs.id = (
    SELECT id FROM monster_community_summaries
    WHERE monster_id = p.id AND is_primary = 1 LIMIT 1
);

CREATE VIEW monster_stats AS
SELECT ms.monster_id, ms.pick_count, ms.win_count, ms.ban_count, ms.lead_count,
       ms.pick_rate, ms.win_rate, ms.ban_rate, ms.lead_rate
FROM monster_stat_rows ms
JOIN data_snapshots ds ON ds.id = ms.snapshot_id AND ds.is_current = 1;

CREATE VIEW monster_tags AS
SELECT monster_id, tag_key AS tag FROM monster_tag_links;

CREATE VIEW nightmare_picks AS
SELECT nm.id, nm.monster_id, nm.opponent1_monster_id, nm.opponent2_monster_id,
       nm.win_rate, nm.win_total, nm.pick_total
FROM nightmare_matchups nm
JOIN data_snapshots ds ON ds.id = nm.snapshot_id AND ds.is_current = 1;
"""


def ensure_admin_user(conn, token_arg, expires):
    row = conn.execute(
        "SELECT id, token FROM t_users WHERE username = 'admin' ORDER BY id LIMIT 1"
    ).fetchone()
    if row is None:
        token = token_arg or secrets.token_urlsafe(32)
        conn.execute(
            """
            INSERT INTO t_users (mac, username, token, created_at, expires_at)
            VALUES (?, 'admin', ?, ?, ?)
            """,
            (machine_mac(), token, utc_now(), expires),
        )
    elif token_arg:
        conn.execute(
            "UPDATE t_users SET token = ? WHERE username = 'admin'",
            (token_arg,),
        )
    token = conn.execute(
        "SELECT token FROM t_users WHERE username = 'admin' ORDER BY id LIMIT 1"
    ).fetchone()[0]
    return token


def build_database(db_path, token=None, expires="2099-12-31T23:59:59+00:00"):
    metadata = load_metadata()
    base_stats = load_base_stats()
    tags = load_tags()
    stats = load_stats()
    nightmare = load_nightmare()
    images = scan_images()
    pairs, original_filenames = normalize_awakened_forms(metadata)

    if not metadata:
        raise RuntimeError(f"no monster metadata found under {DATA_DIR}")

    Path(db_path).parent.mkdir(parents=True, exist_ok=True)
    conn = sqlite3.connect(db_path)
    try:
        conn.execute("PRAGMA foreign_keys = OFF")
        # SQLite does not allow DROP VIEW on a table name (or vice versa), so
        # look up each object's actual type before dropping it.  This lets the
        # same script migrate the old table layout and rebuild the new one.
        drop_names = [
            "monsters", "monster_stats", "monster_tags", "nightmare_picks",
            "nightmare_matchups", "monster_stat_rows", "data_snapshots",
            "monster_assets", "monster_community_summaries", "monster_tag_links",
            "tags", "monster_profiles", "leader_skills", "families", "elements",
            "app_meta",
        ]
        for name in drop_names:
            row = conn.execute(
                "SELECT type FROM sqlite_master WHERE name = ?", (name,)
            ).fetchone()
            if row:
                conn.execute(f"DROP {row[0].upper()} IF EXISTS {name}")
        conn.commit()
        conn.executescript(SCHEMA_SQL)
        conn.execute("PRAGMA foreign_keys = ON")

        now = utc_now()
        conn.executemany(
            "INSERT INTO elements (key, name, sort_order) VALUES (?, ?, ?)",
            ELEMENTS,
        )
        element_ids = {
            row[0]: row[1]
            for row in conn.execute("SELECT key, id FROM elements").fetchall()
        }

        # Families: resolve the legacy family name/id combinations into a
        # canonical family row, preferring the first non-null external id.
        family_names = {}
        family_external = {}
        for mid, raw in metadata.items():
            name = raw.get("family_name")
            if not name:
                continue
            name = str(name).strip()
            key = name.casefold()
            family_names.setdefault(key, name)
            ext = int_or_none(raw.get("family_id"))
            if ext is not None:
                family_external.setdefault(key, set()).add(ext)
        family_ids = {}
        for key, name in sorted(family_names.items()):
            external_ids = sorted(family_external.get(key, ()))
            if len(external_ids) > 1:
                print(
                    f"warning: family {name!r} has multiple external ids "
                    f"{external_ids}; using {external_ids[0]}",
                    file=sys.stderr,
                )
            external = external_ids[0] if external_ids else None
            conn.execute(
                "INSERT INTO families (name, external_id) VALUES (?, ?)",
                (name, external),
            )
            family_ids[key] = conn.execute(
                "SELECT id FROM families WHERE name = ? COLLATE NOCASE",
                (name,),
            ).fetchone()[0]

        leader_skill_cache = {}

        def leader_skill_id(attribute, amount, area):
            if attribute is None and amount is None and area is None:
                return None
            key = (
                str(attribute) if attribute is not None else None,
                int_or_none(amount),
                str(area) if area is not None else None,
            )
            if key in leader_skill_cache:
                return leader_skill_cache[key]
            conn.execute(
                "INSERT OR IGNORE INTO leader_skills (attribute, amount, area) VALUES (?, ?, ?)",
                key,
            )
            row = conn.execute(
                "SELECT id FROM leader_skills WHERE attribute IS ? AND amount IS ? AND area IS ?",
                key,
            ).fetchone()
            leader_skill_cache[key] = row[0]
            return row[0]

        monster_ids = set(metadata)
        unknown_elements = {}
        monster_rows = []
        for mid, raw in sorted(metadata.items()):
            name = raw.get("name")
            element = (raw.get("element") or "").strip().lower()
            if not element:
                raise RuntimeError(f"monster {mid} has no element")
            if element not in element_ids:
                canonical = element[:1].upper() + element[1:]
                conn.execute(
                    "INSERT INTO elements (key, name, sort_order) VALUES (?, ?, ?)",
                    (element, canonical, len(element_ids) + 100),
                )
                element_ids[element] = conn.execute(
                    "SELECT id FROM elements WHERE key = ?", (element,)
                ).fetchone()[0]
                unknown_elements[element] = canonical
            base = base_stats.get(mid, {})
            natural_stars = raw.get("natural_stars")
            if natural_stars is None:
                natural_stars = base.get("natural_stars")
            family_id = None
            family_name = raw.get("family_name")
            if family_name:
                family_id = family_ids[str(family_name).strip().casefold()]
            monster_rows.append(
                (
                    mid,
                    str(name),
                    element_ids[element],
                    family_id,
                    int_or_none(natural_stars),
                    int_or_none(base.get("base_hp")),
                    int_or_none(base.get("base_attack")),
                    int_or_none(base.get("base_defense")),
                    int_or_none(base.get("base_speed")),
                    int_or_none(base.get("crit_rate")),
                    leader_skill_id(
                        raw.get("leader_skill_attribute"),
                        raw.get("leader_skill_amount"),
                        raw.get("leader_skill_area"),
                    ),
                    now,
                    now,
                )
            )

        conn.executemany(
            """
            INSERT INTO monster_profiles (
                id, name, element_id, family_id, natural_stars,
                base_hp, base_attack, base_defense, base_speed, crit_rate,
                leader_skill_id, created_at, updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            monster_rows,
        )

        # Tag definitions (the 13 known skill tags plus any unknown keys in data).
        tag_labels = list(TAG_LABELS)
        known_tag_keys = {key for key, _ in tag_labels}
        for tag_list in tags.values():
            for tag in tag_list:
                if tag not in known_tag_keys:
                    known_tag_keys.add(tag)
                    tag_labels.append((tag, tag))
        tag_rows = [
            (key, label, "skill", None, index, now, now)
            for index, (key, label) in enumerate(tag_labels, 1)
        ]
        conn.executemany(
            """
            INSERT INTO tags (key, label, category, description, sort_order, created_at, updated_at)
            VALUES (?, ?, ?, ?, ?, ?, ?)
            """,
            tag_rows,
        )
        tag_links = []
        for mid, tag_list in tags.items():
            if mid not in monster_ids:
                continue
            for tag in tag_list:
                tag_links.append((mid, tag))
        conn.executemany(
            "INSERT OR IGNORE INTO monster_tag_links (monster_id, tag_key) VALUES (?, ?)",
            tag_links,
        )

        # Community build summaries (one primary row per source entry group).
        summary_rows = []
        for mid, raw in sorted(metadata.items()):
            summaries = raw.get("monster_community_summary") or []
            if not isinstance(summaries, list):
                continue
            for index, summary in enumerate(summaries):
                if not isinstance(summary, dict):
                    continue
                total = int_or_none(summary.get("total_builds_analyzed"))
                summary_rows.append(
                    (
                        mid,
                        summary.get("top_rune_set"),
                        total if total is not None else 0,
                        1 if index == 0 else 0,
                        "bak",
                        now,
                        now,
                    )
                )
        conn.executemany(
            """
            INSERT INTO monster_community_summaries (
                monster_id, top_rune_set, total_builds_analyzed, is_primary,
                source, created_at, updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?)
            """,
            summary_rows,
        )

        # Current statistics snapshot.
        conn.execute(
            """
            INSERT INTO data_snapshots (slug, label, source, captured_at, is_current, created_at, updated_at)
            VALUES ('current', '当前数据', 'bak', ?, 1, ?, ?)
            """,
            (now, now, now),
        )
        snapshot_id = conn.execute(
            "SELECT id FROM data_snapshots WHERE slug = 'current'"
        ).fetchone()[0]
        stat_rows = []
        for mid, raw in sorted(stats.items()):
            if mid not in monster_ids:
                continue
            stat_rows.append(
                (
                    snapshot_id,
                    mid,
                    int_or_none(raw.get("pick_count")),
                    int_or_none(raw.get("win_count")),
                    int_or_none(raw.get("ban_count")),
                    int_or_none(raw.get("lead_count")),
                    float_or_none(raw.get("pick_rate")),
                    float_or_none(raw.get("win_rate")),
                    float_or_none(raw.get("ban_rate")),
                    float_or_none(raw.get("lead_rate")),
                    now,
                )
            )
        conn.executemany(
            """
            INSERT INTO monster_stat_rows (
                snapshot_id, monster_id, pick_count, win_count, ban_count, lead_count,
                pick_rate, win_rate, ban_rate, lead_rate, updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            stat_rows,
        )

        # Nightmare matchups.  All source ids must exist as monsters.
        nightmare_rows = []
        for subject, opponent1, opponent2, win_rate, win_total, pick_total in nightmare:
            if subject not in monster_ids or opponent1 not in monster_ids or opponent2 not in monster_ids:
                continue
            nightmare_rows.append(
                (
                    snapshot_id,
                    subject,
                    opponent1,
                    opponent2,
                    win_rate,
                    win_total,
                    pick_total,
                    now,
                )
            )
        conn.executemany(
            """
            INSERT OR IGNORE INTO nightmare_matchups (
                snapshot_id, monster_id, opponent1_monster_id, opponent2_monster_id,
                win_rate, win_total, pick_total, updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
            """,
            nightmare_rows,
        )

        # Icons are stored in the database so the single binary can initialize
        # a self-contained writable data file and the admin UI can replace them.
        asset_rows = []

        def append_asset(mid, role, filename, source, path, is_primary):
            data = path.read_bytes()
            ext = path.suffix.lower()
            width, height = image_dimensions(data)
            asset_rows.append(
                (
                    mid,
                    role,
                    filename,
                    source,
                    MIME_TYPES.get(ext, "application/octet-stream"),
                    width,
                    height,
                    len(data),
                    hashlib.sha256(data).hexdigest(),
                    sqlite3.Binary(data),
                    is_primary,
                    0,
                    now,
                    now,
                )
            )

        for mid, path in sorted(images.items()):
            if mid not in monster_ids:
                continue
            raw = metadata.get(mid, {})
            primary_path = path
            primary_source = raw.get("image_filename")
            if mid in pairs and pairs[mid] in images:
                awakened = metadata.get(pairs[mid], {})
                primary_path = images[pairs[mid]]
                primary_source = awakened.get("image_filename", primary_source)
            ext = primary_path.suffix.lower()
            append_asset(mid, "icon", f"{mid}{ext}", primary_source, primary_path, 1)
            if primary_path != path:
                # Keep the pre-awakening icon for image matching only.
                match_ext = path.suffix.lower()
                append_asset(
                    mid,
                    "match",
                    f"{mid}-match{match_ext}",
                    original_filenames.get(mid),
                    path,
                    0,
                )
        conn.executemany(
            """
            INSERT INTO monster_assets (
                monster_id, role, filename, source_filename, mime, width, height,
                byte_size, sha256, data, is_primary, sort_order, created_at, updated_at
            ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
            """,
            asset_rows,
        )

        conn.executemany(
            "INSERT INTO app_meta (key, value) VALUES (?, ?)",
            [
                ("schema_version", str(SCHEMA_VERSION)),
                ("app_name", "summonerswarwiki"),
                ("seeded_from", "bak"),
                ("seeded_at", now),
            ],
        )

        token = ensure_admin_user(conn, token, expires)
        for statement in VIEW_SQL.split(";"):
            statement = statement.strip()
            if statement:
                conn.execute(statement)
        conn.execute(f"PRAGMA user_version = {SCHEMA_VERSION}")

        violations = conn.execute("PRAGMA foreign_key_check").fetchall()
        if violations:
            raise RuntimeError(f"foreign key check failed: {violations[:10]}")
        conn.commit()

        counts = {
            "monsters": conn.execute("SELECT COUNT(*) FROM monster_profiles").fetchone()[0],
            "families": conn.execute("SELECT COUNT(*) FROM families").fetchone()[0],
            "tags": conn.execute("SELECT COUNT(*) FROM tags").fetchone()[0],
            "tag_links": conn.execute("SELECT COUNT(*) FROM monster_tag_links").fetchone()[0],
            "summaries": conn.execute("SELECT COUNT(*) FROM monster_community_summaries").fetchone()[0],
            "stats": conn.execute("SELECT COUNT(*) FROM monster_stat_rows").fetchone()[0],
            "nightmare": conn.execute("SELECT COUNT(*) FROM nightmare_matchups").fetchone()[0],
            "assets": conn.execute("SELECT COUNT(*) FROM monster_assets").fetchone()[0],
            "users": conn.execute("SELECT COUNT(*) FROM t_users").fetchone()[0],
        }
        return token, counts
    finally:
        conn.close()


def main():
    parser = argparse.ArgumentParser(
        description="Build the normalized Summoners War SQLite database from bak/ archives"
    )
    parser.add_argument("--db", default=str(DEFAULT_DB))
    parser.add_argument(
        "--token",
        help="set the admin token (default: preserve existing admin token, or generate one)",
    )
    parser.add_argument(
        "--expires",
        default="2099-12-31T23:59:59+00:00",
        help="expiry for a newly-created admin user",
    )
    args = parser.parse_args()

    db_path = Path(args.db)
    if not db_path.is_absolute():
        db_path = Path.cwd() / db_path
    started = time.time()
    token, counts = build_database(str(db_path), token=args.token, expires=args.expires)
    elapsed = time.time() - started
    print(f"wrote database to {db_path} in {elapsed:.2f}s")
    for key, value in counts.items():
        print(f"  {key}: {value}")
    print(f"admin token: {token}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
