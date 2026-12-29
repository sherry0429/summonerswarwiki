"""Data loading and record assembly for the Summoners War monster server.

Sources
-------
The repository archives the original JSON and icons under ``bak/``.  The legacy
JSON-backed ``DataStore`` falls back to that directory automatically.
* ``monsters.json`` and every ``monsters/*.json`` chunk: monster attributes.
  The chunked files are the full bestiary; ``monsters.json`` is kept as a
  backwards-compatible fallback/subset.  Records are merged and de-duplicated by
  monster id.
* ``get_top_monsters_by_stat.json``: pick/win/ban/lead statistics.
* ``nightmare/nightmare_<id>.json``: opponent duo statistics.
* ``images/<id>.<ext>``: icons.  Icons are discovered dynamically, so dropping
  new files into ``images/`` is enough (the server rebuilds its index on the
  next search).  A monster without an icon gets the placeholder and is excluded
  from image matching.
"""

import base64
import difflib
import json
import math
import os
import threading
import time
from functools import lru_cache
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Tuple
from urllib.parse import quote

from PIL import Image

from matcher import ImageMatcher, MatchResult, detect_monster_tile

ROOT = Path(__file__).resolve().parent
IMAGE_EXTS = (".png", ".webp", ".jpg", ".jpeg")
ELEMENT_NAMES = {
    "water": "Water",
    "fire": "Fire",
    "wind": "Wind",
    "light": "Light",
    "dark": "Dark",
}

PLACEHOLDER_PATH = ROOT / "src" / "web" / "placeholder.svg"
BASE_STATS_FILE = "monster_base_stats.json"
TAGS_FILE = "monster_tags.json"
NIGHTMARE_DEFAULT_LIMIT = 3
TAG_LABELS = {
    "aoe_strip": "群体清除",
    "aoe_immunity": "群体免疫",
    "hp_damage": "体力输出手",
    "atk_damage": "攻击输出手",
    "breaker": "强拆输出手",
    "defense_break": "破甲位",
    "offturn_support": "回合外辅助",
    "speed_lead": "抢先辅助",
    "control": "控制辅助",
    "oblivion": "忘却",
    "interrupt": "打断辅助",
    "healer": "恢复辅助",
    "cleanse": "解除状态",
}
TAG_ALIASES = {label: key for key, label in TAG_LABELS.items()}
TAG_ALIASES.update({key: key for key in TAG_LABELS})
LIST_SORT_FIELDS = {
    "stars": "natural_stars",
    "natural_stars": "natural_stars",
    "hp": "base_hp",
    "health": "base_hp",
    "defense": "base_defense",
    "def": "base_defense",
    "speed": "base_speed",
    "spd": "base_speed",
    "attack": "base_attack",
    "atk": "base_attack",
    "crit": "crit_rate",
    "crit_rate": "crit_rate",
    "name": "name",
    "id": "id",
    "monster_id": "id",
}
STATS_FIELDS = (
    "pick_rate",
    "win_rate",
    "ban_rate",
    "lead_rate",
    "pick_count",
    "win_count",
    "ban_count",
    "lead_count",
)


def log(msg: str) -> None:
    print(msg, flush=True)


def normalize_name(value: Optional[str]) -> str:
    if not value:
        return ""
    return " ".join(str(value).casefold().split())


def loose_name(value: Optional[str]) -> str:
    return "".join(ch for ch in normalize_name(value) if ch.isalnum())


def element_name(value: Optional[str]) -> Optional[str]:
    if not value:
        return None
    v = str(value).strip()
    return ELEMENT_NAMES.get(v.casefold(), v)


def display_name_for(meta: dict, monster_id: int) -> str:
    name = meta.get("name")
    if not name:
        return f"Monster #{monster_id}"
    family = str(meta.get("family_name") or "").strip()
    # Stylized awakened names such as "7R1X" read like codes; show the base
    # family name in the UI while keeping the official name searchable.
    if family and str(name).isalnum() and any(ch.isdigit() for ch in str(name)):
        return family
    return str(name)


def int_or_none(value) -> Optional[int]:
    try:
        return int(value)
    except (TypeError, ValueError):
        return None


def float_or_none(value) -> Optional[float]:
    try:
        out = float(value)
    except (TypeError, ValueError):
        return None
    return out if math.isfinite(out) else None


def read_placeholder_svg() -> bytes:
    try:
        return PLACEHOLDER_PATH.read_bytes()
    except OSError:
        return (
            b'<svg xmlns="http://www.w3.org/2000/svg" width="200" height="200" '
            b'viewBox="0 0 200 200"><rect width="200" height="200" rx="24" '
            b'fill="#161b26"/><circle cx="100" cy="78" r="34" fill="#2b3446"/>'
            b'<path d="M42 182c4-38 27-58 58-58s54 20 58 58z" fill="#2b3446"/>'
            b"</svg>"
        )


PLACEHOLDER_SVG = read_placeholder_svg()
PLACEHOLDER_DATA_URL = "data:image/svg+xml;base64," + base64.b64encode(PLACEHOLDER_SVG).decode("ascii")


def mime_for_suffix(suffix: str) -> str:
    suffix = suffix.lower()
    return {
        ".png": "image/png",
        ".webp": "image/webp",
        ".jpg": "image/jpeg",
        ".jpeg": "image/jpeg",
        ".svg": "image/svg+xml",
    }.get(suffix, "application/octet-stream")


class DataStore:
    """All loaded datasets plus the image matcher, rebuildable in place."""

    def __init__(self, root: Path = ROOT, *, log_fn: Callable[[str], None] = log,
                 url_prefix: str = "") -> None:
        self.root = Path(root)
        # Runtime data JSON and icon binaries were archived under bak/.  Keep
        # the old JSON/SQLite demo paths working for reference and tests.
        self.data_root = self.root / "bak" if (self.root / "bak").is_dir() else self.root
        images_root = self.root / "images"
        if not images_root.is_dir():
            images_root = self.root / "bak" / "images"
        self.images_root = images_root
        self.log = log_fn
        self.lock = threading.RLock()
        # Prefix used when generating absolute URLs (e.g. "/swapii" when the
        # service is reverse-proxied under a sub-path).
        self.url_prefix = (url_prefix or "").rstrip("/")

        self.metas = {}
        self.stats = {}
        self.images = {}
        self.matcher = None
        self.element_ids = {}
        self.nightmare = {}
        self.signature = None
        self.last_check = 0.0
        self.last_rebuild = 0.0
        self.last_build_seconds = 0.0
        self.build_count = 0
        self.name_index = []
        self.family_index = []

        # nightmare data is loaded lazily; loading 993 files at startup is
        # unnecessary and slows start-up.  rebuild() records the source
        # signature used by ensure_fresh().
        self.rebuild()

    # ------------------------------------------------------------------
    # Discovery / rebuild
    # ------------------------------------------------------------------

    def _metadata_files(self):
        files = []
        monsters_dir = self.data_root / "monsters"
        if monsters_dir.is_dir():
            files.extend(sorted(monsters_dir.glob("*.json")))
        base = self.data_root / "monsters.json"
        if base.is_file():
            files.append(base)
        return files

    def _image_files(self):
        images_dir = self.images_root
        if not images_dir.is_dir():
            return {}
        chosen = {}
        for entry in os.scandir(images_dir):
            if not entry.is_file():
                continue
            name = entry.name
            if name.startswith((".", "_")):
                continue
            stem, suffix = os.path.splitext(name)
            if not stem.isdigit() or suffix.lower() not in IMAGE_EXTS:
                continue
            mid = int(stem)
            old = chosen.get(mid)
            if old is None:
                chosen[mid] = Path(entry.path)
                continue
            # Prefer PNG, then WebP, then JPEG; otherwise take the newest file.
            old_rank = IMAGE_EXTS.index(old.suffix.lower()) if old.suffix.lower() in IMAGE_EXTS else 99
            new_rank = IMAGE_EXTS.index(suffix.lower())
            if new_rank < old_rank:
                chosen[mid] = Path(entry.path)
            elif new_rank == old_rank:
                try:
                    if entry.stat().st_mtime_ns > old.stat().st_mtime_ns:
                        chosen[mid] = Path(entry.path)
                except OSError:
                    pass
        return chosen

    def compute_signature(self):
        """Cheap-ish fingerprint of every source file relevant to the index."""
        items = []
        for path in self._metadata_files():
            try:
                st = path.stat()
                items.append(("meta", path.name, st.st_mtime_ns, st.st_size))
            except OSError:
                pass
        stats_path = self.data_root / "get_top_monsters_by_stat.json"
        if stats_path.is_file():
            st = stats_path.stat()
            items.append(("stats", stats_path.name, st.st_mtime_ns, st.st_size))
        base_stats_path = self.data_root / BASE_STATS_FILE
        if base_stats_path.is_file():
            st = base_stats_path.stat()
            items.append(("base_stats", base_stats_path.name, st.st_mtime_ns, st.st_size))
        tags_path = self.data_root / TAGS_FILE
        if tags_path.is_file():
            st = tags_path.stat()
            items.append(("tags", tags_path.name, st.st_mtime_ns, st.st_size))
        images_dir = self.images_root
        if images_dir.is_dir():
            for entry in os.scandir(images_dir):
                if not entry.is_file():
                    continue
                stem, suffix = os.path.splitext(entry.name)
                if stem.isdigit() and suffix.lower() in IMAGE_EXTS:
                    try:
                        st = entry.stat()
                        items.append(("image", entry.name, st.st_mtime_ns, st.st_size))
                    except OSError:
                        pass
        items.sort()
        return tuple(items)

    def ensure_fresh(self):
        """Rebuild when source files changed; throttled to once per second."""
        now = time.monotonic()
        if now - self.last_check < 1.0:
            return False
        self.last_check = now
        sig = self.compute_signature()
        if sig == self.signature:
            return False
        with self.lock:
            # Another request may have rebuilt while we were scanning.
            if self.compute_signature() != self.signature:
                self.log("source files changed; rebuilding index…")
                self.rebuild()
                return True
        return False

    def rebuild(self):
        started = time.perf_counter()
        with self.lock:
            metas = self._load_metadata()
            stats = self._load_stats()
            base_stats = self._load_base_stats()
            tags = self._load_tags()
            images = self._image_files()

            # Make ids that appear only in stats/nightmare/image files
            # addressable by id even when metadata has not caught up yet.
            extra_ids = set(stats) | set(images)
            nightmare_dir = self.data_root / "nightmare"
            if nightmare_dir.is_dir():
                for path in nightmare_dir.glob("nightmare_*.json"):
                    stem = path.stem[len("nightmare_") :]
                    if stem.isdigit():
                        extra_ids.add(int(stem))
            for mid in sorted(extra_ids):
                if mid not in metas:
                    metas[mid] = {
                        "id": mid,
                        "name": None,
                        "element": None,
                        "family_name": None,
                        "family_id": None,
                        "natural_stars": None,
                        "image_filename": None,
                        "base_hp": None,
                        "base_attack": None,
                        "base_defense": None,
                        "base_speed": None,
                        "crit_rate": None,
                        "leader_skill_attribute": None,
                        "leader_skill_amount": None,
                        "leader_skill_area": None,
                        "monster_community_summary": [],
                        "tags": [],
                    }

            # Base stats and natural-star data come from the local enrichment
            # file generated from the community bestiary.  They are merged into
            # the metadata so every record (search, list, detail) is complete.
            base_stat_fields = (
                "natural_stars",
                "base_hp",
                "base_attack",
                "base_defense",
                "base_speed",
                "crit_rate",
            )
            for mid, extra in base_stats.items():
                meta = metas.setdefault(
                    mid,
                    {
                        "id": mid,
                        "name": None,
                        "element": None,
                        "family_name": None,
                        "family_id": None,
                        "natural_stars": None,
                        "image_filename": None,
                        "base_hp": None,
                        "base_attack": None,
                        "base_defense": None,
                        "base_speed": None,
                        "crit_rate": None,
                        "leader_skill_attribute": None,
                        "leader_skill_amount": None,
                        "leader_skill_area": None,
                        "monster_community_summary": [],
                        "tags": [],
                    },
                )
                for field in base_stat_fields:
                    value = extra.get(field)
                    if value is not None:
                        meta[field] = value

            # Skill-derived tags are merged last so the list/detail records can
            # expose them without changing the source metadata files.
            for mid, tag_list in tags.items():
                meta = metas.get(mid)
                if meta is None:
                    continue
                meta["tags"] = [
                    key for key in tag_list if isinstance(key, str) and key in TAG_LABELS
                ]

            matcher = ImageMatcher(images, log=self.log)
            # Group indexed icons by element so a card query can match the
            # element first and only then rank the monster art.
            by_element = {}
            for mid in matcher.ids:
                element = element_name(metas.get(mid, {}).get("element"))
                if element:
                    by_element.setdefault(element, set()).add(mid)
            self.element_ids = by_element
            self.metas = metas
            self.stats = stats
            self.images = images
            self.matcher = matcher
            self.nightmare = {}
            self.build_count += 1
            self.last_rebuild = time.perf_counter()
            self.last_build_seconds = self.last_rebuild - started
            self._build_name_index()
            self.signature = self.compute_signature()
            self.log(
                f"index rebuilt: {len(metas)} monsters, {len(images)} icons, "
                f"{len(stats)} stat rows in {self.last_rebuild - started:.2f}s"
            )

    def _load_metadata(self):
        merged = {}
        files = self._metadata_files()
        # Read chunks first (they are the full list); the base file only fills
        # gaps, never overwrites richer chunk records.
        chunks = [p for p in files if p.name != "monsters.json"]
        bases = [p for p in files if p.name == "monsters.json"]
        for path in chunks + bases:
            try:
                data = json.loads(path.read_text(encoding="utf-8"))
            except Exception as exc:
                self.log(f"warning: cannot read {path.name}: {exc}")
                continue
            if isinstance(data, dict):
                for key in ("data", "result", "rows", "monsters", "items"):
                    if isinstance(data.get(key), list):
                        data = data[key]
                        break
            if not isinstance(data, list):
                self.log(f"warning: {path.name} is not a monster list; skipped")
                continue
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

    def _load_stats(self):
        path = self.data_root / "get_top_monsters_by_stat.json"
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except Exception as exc:
            self.log(f"warning: cannot read {path.name}: {exc}")
            return {}
        if isinstance(data, dict):
            for key in ("data", "result", "rows", "monsters", "items"):
                if isinstance(data.get(key), list):
                    data = data[key]
                    break
        if not isinstance(data, list):
            return {}
        stats = {}
        for raw in data:
            if not isinstance(raw, dict):
                continue
            mid = int_or_none(raw.get("monster_id", raw.get("id")))
            if mid is None:
                continue
            if mid in stats:
                old = stats[mid]
                if (float_or_none(raw.get("pick_count")) or 0) <= (
                    float_or_none(old.get("pick_count")) or 0
                ):
                    continue
            stats[mid] = raw
        return stats

    def _load_base_stats(self):
        """Load the local base-stat/natural-star enrichment keyed by id."""
        path = self.data_root / BASE_STATS_FILE
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except Exception as exc:
            self.log(f"warning: cannot read {path.name}: {exc}")
            return {}
        if isinstance(data, dict):
            for key in ("data", "result", "rows", "monsters", "items"):
                if isinstance(data.get(key), list):
                    data = data[key]
                    break
        if not isinstance(data, list):
            self.log(f"warning: {path.name} is not a monster list; skipped")
            return {}
        out = {}
        for raw in data:
            if not isinstance(raw, dict):
                continue
            mid = int_or_none(raw.get("id", raw.get("monster_id")))
            if mid is None:
                continue
            out[mid] = raw
        return out

    def _load_tags(self):
        """Load skill-derived tags keyed by monster id."""
        path = self.data_root / TAGS_FILE
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except Exception as exc:
            self.log(f"warning: cannot read {path.name}: {exc}")
            return {}
        if isinstance(data, dict):
            for key in ("data", "result", "rows", "monsters", "items"):
                if isinstance(data.get(key), list):
                    data = data[key]
                    break
        if not isinstance(data, list):
            self.log(f"warning: {path.name} is not a monster list; skipped")
            return {}
        out = {}
        for raw in data:
            if not isinstance(raw, dict):
                continue
            mid = int_or_none(raw.get("id", raw.get("monster_id")))
            if mid is None:
                continue
            raw_tags = raw.get("tags") or []
            if not isinstance(raw_tags, list):
                continue
            tags = []
            for tag in raw_tags:
                key = TAG_ALIASES.get(str(tag).strip())
                if key and key not in tags:
                    tags.append(key)
            out[mid] = tags
        return out

    def _build_name_index(self):
        names = []
        families = []
        for mid, meta in self.metas.items():
            n = normalize_name(meta.get("name"))
            if n:
                names.append((n, mid))
            fam = normalize_name(meta.get("family_name"))
            if fam:
                families.append((fam, mid))
        self.name_index = names
        self.family_index = families

    # ------------------------------------------------------------------
    # Images / base64
    # ------------------------------------------------------------------

    def image_path(self, monster_id: int):
        return self.images.get(monster_id)

    @lru_cache(maxsize=192)
    def _image_data_url(self, path_str: str, mtime_ns: int, size: int) -> str:
        path = Path(path_str)
        try:
            data = path.read_bytes()
        except OSError:
            return PLACEHOLDER_DATA_URL
        return f"data:{mime_for_suffix(path.suffix)};base64," + base64.b64encode(data).decode("ascii")

    def _url(self, path: str) -> str:
        return self.url_prefix + path

    def image_object(self, monster_id: int, *, embed: bool) -> dict:
        path = self.images.get(monster_id)
        if path is None:
            return {
                "available": False,
                "filename": None,
                "url": self._url("/static/placeholder.svg"),
                "base64": PLACEHOLDER_DATA_URL if embed else None,
            }
        try:
            st = path.stat()
            data_url = self._image_data_url(str(path), st.st_mtime_ns, st.st_size) if embed else None
        except OSError:
            data_url = PLACEHOLDER_DATA_URL if embed else None
        return {
            "available": True,
            "filename": path.name,
            "url": self._url("/images/" + quote(path.name)),
            "base64": data_url,
        }

    def image_url(self, monster_id: int) -> str:
        path = self.images.get(monster_id)
        return self._url("/images/" + quote(path.name)) if path else self._url("/static/placeholder.svg")

    # ------------------------------------------------------------------
    # Nightmare
    # ------------------------------------------------------------------

    def _load_nightmare(self, monster_id: int):
        path = self.data_root / "nightmare" / f"nightmare_{monster_id}.json"
        try:
            st = path.stat()
        except OSError:
            return []
        cached = self.nightmare.get(monster_id)
        if cached and cached[0] == st.st_mtime_ns:
            return cached[1]
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except Exception as exc:
            self.log(f"warning: cannot read {path.name}: {exc}")
            data = []
        if isinstance(data, dict):
            for key in ("data", "result", "rows", "items"):
                if isinstance(data.get(key), list):
                    data = data[key]
                    break
        if not isinstance(data, list):
            data = []
        self.nightmare[monster_id] = (st.st_mtime_ns, data)
        return data

    def _mini_monster(self, monster_id: int, *, embed: bool) -> dict:
        meta = self.metas.get(monster_id) or {}
        stats = self.stats.get(monster_id) or {}
        name = meta.get("name")
        image = self.image_object(monster_id, embed=embed)
        return {
            "monster_id": monster_id,
            "id": monster_id,
            "name": name,
            "display_name": display_name_for(meta, monster_id),
            "element": element_name(meta.get("element")),
            "family_name": meta.get("family_name"),
            "pick_rate": float_or_none(stats.get("pick_rate")),
            "image": image,
            "image_base64": image.get("base64"),
            "image_url": self.image_url(monster_id),
            "image_available": monster_id in self.images,
        }

    def nightmare_picks(self, monster_id: int, *, embed_opponents: bool = False,
                        limit=NIGHTMARE_DEFAULT_LIMIT):
        raw = self._load_nightmare(monster_id)
        picks = []
        for entry in raw:
            if not isinstance(entry, dict):
                continue
            o1 = int_or_none(entry.get("opponent1_monster_id"))
            o2 = int_or_none(entry.get("opponent2_monster_id"))
            if o1 is None or o2 is None:
                continue
            picks.append(
                {
                    "opponent1_monster_id": o1,
                    "opponent2_monster_id": o2,
                    "opponent1": self._mini_monster(o1, embed=embed_opponents),
                    "opponent2": self._mini_monster(o2, embed=embed_opponents),
                    "win_rate": float_or_none(entry.get("win_rate")),
                    "win_total": int_or_none(entry.get("win_total")),
                    "pick_total": int_or_none(entry.get("pick_total")),
                }
            )
        picks.sort(
            key=lambda p: (
                -(p.get("pick_total") or 0),
                -(p.get("win_total") or 0),
            )
        )
        for i, pick in enumerate(picks, 1):
            pick["rank"] = i
        if limit is not None and limit > 0:
            picks = picks[:limit]
        return picks

    def nightmare_total(self, monster_id: int):
        """Number of valid opponent duos before the display limit is applied."""
        raw = self._load_nightmare(monster_id)
        total = 0
        for entry in raw:
            if not isinstance(entry, dict):
                continue
            if int_or_none(entry.get("opponent1_monster_id")) is None:
                continue
            if int_or_none(entry.get("opponent2_monster_id")) is None:
                continue
            total += 1
        return total

    # ------------------------------------------------------------------
    # Full records / search
    # ------------------------------------------------------------------

    def _tag_objects(self, meta):
        tags = meta.get("tags") or []
        return [
            {"key": key, "label": TAG_LABELS[key]}
            for key in tags
            if key in TAG_LABELS
        ]

    def build_record(self, monster_id: int, *, embed: str = "all",
                     nightmare_limit=NIGHTMARE_DEFAULT_LIMIT):
        meta = self.metas.get(monster_id) or {}
        stats = self.stats.get(monster_id) or {}
        name = meta.get("name")
        element = element_name(meta.get("element"))
        embed_primary = embed in ("primary", "all")
        embed_opponents = embed == "all"

        stats_out = {key: stats.get(key) for key in STATS_FIELDS} if stats else None
        nightmare_picks = self.nightmare_picks(
            monster_id, embed_opponents=embed_opponents, limit=nightmare_limit
        )
        nightmare_total = self.nightmare_total(monster_id)
        image = self.image_object(monster_id, embed=embed_primary)
        record = {
            "monster_id": monster_id,
            "id": monster_id,
            "name": name,
            "display_name": display_name_for(meta, monster_id),
            "element": element,
            "family_name": meta.get("family_name"),
            "family_id": meta.get("family_id"),
            "natural_stars": int_or_none(meta.get("natural_stars")),
            "image_filename": meta.get("image_filename"),
            "base_hp": int_or_none(meta.get("base_hp")),
            "base_attack": int_or_none(meta.get("base_attack")),
            "base_defense": int_or_none(meta.get("base_defense")),
            "base_speed": int_or_none(meta.get("base_speed")),
            "crit_rate": int_or_none(meta.get("crit_rate")),
            "tags": self._tag_objects(meta),
            "leader_skill_attribute": meta.get("leader_skill_attribute"),
            "leader_skill_amount": int_or_none(meta.get("leader_skill_amount")),
            "leader_skill_area": meta.get("leader_skill_area"),
            "leader_skill": {
                "attribute": meta.get("leader_skill_attribute"),
                "amount": int_or_none(meta.get("leader_skill_amount")),
                "area": meta.get("leader_skill_area"),
            },
            "monster_community_summary": meta.get("monster_community_summary") or [],
            "pick_rate": float_or_none(stats.get("pick_rate")),
            "win_rate": float_or_none(stats.get("win_rate")),
            "ban_rate": float_or_none(stats.get("ban_rate")),
            "lead_rate": float_or_none(stats.get("lead_rate")),
            "pick_count": int_or_none(stats.get("pick_count")),
            "win_count": int_or_none(stats.get("win_count")),
            "ban_count": int_or_none(stats.get("ban_count")),
            "lead_count": int_or_none(stats.get("lead_count")),
            "stats": stats_out,
            "has_stats": stats_out is not None,
            "image": image,
            "image_base64": image.get("base64"),
            "image_url": self.image_url(monster_id),
            "image_available": monster_id in self.images,
            "nightmare_picks": nightmare_picks,
            "nightmare_available": nightmare_total > 0,
            "nightmare_total": nightmare_total,
            "nightmare_returned": len(nightmare_picks),
        }
        return record

    def summary(self, monster_id: int, *, embed: bool = False):
        meta = self.metas.get(monster_id) or {}
        stats = self.stats.get(monster_id) or {}
        name = meta.get("name")
        image = self.image_object(monster_id, embed=embed)
        return {
            "monster_id": monster_id,
            "name": name,
            "display_name": display_name_for(meta, monster_id),
            "element": element_name(meta.get("element")),
            "family_name": meta.get("family_name"),
            "pick_rate": float_or_none(stats.get("pick_rate")),
            "image": image,
            "image_base64": image.get("base64"),
            "image_url": self.image_url(monster_id),
            "image_available": monster_id in self.images,
            "has_stats": bool(stats),
        }

    def list_record(self, monster_id: int) -> dict:
        """Compact record used by the full monster list view."""
        meta = self.metas.get(monster_id) or {}
        stats = self.stats.get(monster_id) or {}
        name = meta.get("name")
        return {
            "monster_id": monster_id,
            "id": monster_id,
            "name": name,
            "display_name": display_name_for(meta, monster_id),
            "element": element_name(meta.get("element")),
            "family_name": meta.get("family_name"),
            "natural_stars": int_or_none(meta.get("natural_stars")),
            "base_hp": int_or_none(meta.get("base_hp")),
            "base_attack": int_or_none(meta.get("base_attack")),
            "base_defense": int_or_none(meta.get("base_defense")),
            "base_speed": int_or_none(meta.get("base_speed")),
            "crit_rate": int_or_none(meta.get("crit_rate")),
            "tags": self._tag_objects(meta),
            "pick_rate": float_or_none(stats.get("pick_rate")),
            "has_stats": bool(stats),
            "image_url": self.image_url(monster_id),
            "image_available": monster_id in self.images,
        }

    def list_monsters(
        self,
        *,
        elements=None,
        stars=None,
        tags=None,
        query=None,
        sort="stars",
        order="desc",
        limit=None,
        offset=0,
    ):
        """Return a filtered, sorted slice of the complete monster catalogue."""
        allowed_elements = set()
        for element in elements or ():
            normalized = element_name(element)
            if normalized:
                allowed_elements.add(normalized.casefold())
        allowed_stars = set()
        for value in stars or ():
            number = int_or_none(value)
            if number is not None:
                allowed_stars.add(number)
        tag_values = [tags] if isinstance(tags, str) else (tags or [])
        allowed_tags = set()
        for value in tag_values:
            key = TAG_ALIASES.get(str(value).strip())
            if key:
                allowed_tags.add(key)
        q = normalize_name(query)

        matched = []
        for mid, meta in self.metas.items():
            element = element_name(meta.get("element"))
            if allowed_elements and (element or "").casefold() not in allowed_elements:
                continue
            star_value = int_or_none(meta.get("natural_stars"))
            if allowed_stars and star_value not in allowed_stars:
                continue
            meta_tags = meta.get("tags") or []
            if allowed_tags and not allowed_tags.intersection(meta_tags):
                continue
            if q:
                name = normalize_name(meta.get("name"))
                family = normalize_name(meta.get("family_name"))
                tag_terms = []
                for key in meta_tags:
                    label = TAG_LABELS.get(key)
                    if label:
                        tag_terms.append(normalize_name(label))
                    tag_terms.append(normalize_name(key))
                if q not in name and q not in family and not any(q in term for term in tag_terms):
                    continue
            matched.append(mid)

        sort_key = LIST_SORT_FIELDS.get(str(sort or "stars").strip().lower(), "natural_stars")
        descending = str(order or "desc").strip().lower() != "asc"

        def name_of(mid):
            return normalize_name((self.metas.get(mid) or {}).get("name"))

        if sort_key == "name":
            matched.sort(key=lambda mid: (name_of(mid), mid), reverse=descending)
        elif sort_key == "id":
            matched.sort(key=lambda mid: mid, reverse=descending)
        else:
            def numeric_key(mid):
                value = int_or_none((self.metas.get(mid) or {}).get(sort_key))
                if descending:
                    return (value is None, -(value or 0), name_of(mid), mid)
                return (value is None, value or 0, name_of(mid), mid)

            matched.sort(key=numeric_key)

        total = len(matched)
        start = max(0, int_or_none(offset) or 0)
        if limit is None:
            selected = matched[start:]
        else:
            selected = matched[start : start + max(0, int_or_none(limit) or 0)]
        return total, [self.list_record(mid) for mid in selected]

    def pick_sort_key(self, monster_id: int):
        stats = self.stats.get(monster_id) or {}
        return (-(float_or_none(stats.get("pick_rate")) or 0.0), monster_id)

    def search_id(self, monster_id: int):
        return [monster_id] if monster_id in self.metas else []

    def search_name(self, query: str, *, limit: int = 20):
        q = normalize_name(query)
        if not q:
            return [], []
        loose_q = loose_name(query)

        exact = []
        prefix = []
        contains = []
        family = []
        for norm, mid in self.name_index:
            if norm == q:
                exact.append(mid)
            elif norm.startswith(q):
                prefix.append(mid)
            elif q in norm:
                contains.append(mid)
        for norm, mid in self.family_index:
            if norm == q or q in norm:
                family.append(mid)

        # Also tolerate punctuation/spacing differences ("Jack-o'-lantern").
        if loose_q and not (exact or prefix or contains):
            for norm, mid in self.name_index:
                loose = "".join(ch for ch in norm if ch.isalnum())
                if loose == loose_q:
                    exact.append(mid)
                elif loose.startswith(loose_q):
                    prefix.append(mid)
                elif loose_q in loose:
                    contains.append(mid)

        chosen = []
        seen = set()
        for bucket in (exact, prefix, contains, family):
            bucket = sorted(set(bucket), key=self.pick_sort_key)
            for mid in bucket:
                if mid in seen:
                    continue
                seen.add(mid)
                chosen.append(mid)
                if len(chosen) >= limit:
                    break
            if len(chosen) >= limit:
                break

        suggestions = []
        if not chosen:
            names = [n for n, _ in self.name_index]
            close = difflib.get_close_matches(q, names, n=8, cutoff=0.55)
            for name in close:
                for norm, mid in self.name_index:
                    if norm == name and mid not in suggestions:
                        suggestions.append(mid)
                        if len(suggestions) >= 8:
                            break
                if len(suggestions) >= 8:
                    break
            suggestions = sorted(suggestions, key=self.pick_sort_key)[:8]
        return chosen, suggestions

    def search_image(self, im: Image.Image, *, top_k: int = 8, elements=None):
        if self.matcher is None:
            raise RuntimeError("image matcher not initialised")
        allowed_ids = None
        if elements:
            allowed = set()
            for element in elements:
                allowed |= self.element_ids.get(element_name(element), set())
            if allowed:
                allowed_ids = allowed
        return self.matcher.search(im, top_k=top_k, allowed_ids=allowed_ids)

    def search_card(self, im: Image.Image, *, top_k: int = 8):
        """Image search for a PvP monster card: element first, then art."""
        tile, metrics = detect_monster_tile(im)
        element = metrics.get("element_hint") if tile else None
        if element:
            return self.search_image(im, top_k=top_k, elements=(element,))
        return self.search_image(im, top_k=top_k)

    def status(self):
        return {
            "monsters": len(self.metas),
            "with_metadata": sum(1 for m in self.metas.values() if m.get("name")),
            "icons": len(self.images),
            "missing_icons": len(self.metas) - len(self.images),
            "stats": len(self.stats),
            "tagged": sum(1 for meta in self.metas.values() if meta.get("tags")),
            "image_index": len(self.matcher) if self.matcher else 0,
            "image_errors": len(self.matcher.errors) if self.matcher else 0,
            "build_seconds": round(self.last_build_seconds, 3),
            "build_count": self.build_count,
            "duplicate_icon_groups": len(self.matcher.duplicate_groups) if self.matcher else 0,
            "url_prefix": self.url_prefix,
        }


def load_store(root: Path = ROOT, *, log_fn: Callable[[str], None] = log,
               url_prefix: str = "") -> DataStore:
    return DataStore(root, log_fn=log_fn, url_prefix=url_prefix)
