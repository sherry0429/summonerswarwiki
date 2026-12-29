"""SQLite-backed data store for the Summoners War lookup server.

The legacy Python runtime reads monsters, tags, stats and nightmare picks from
``summonerswar.db`` through read-only compatibility views.  Images are read
from ``bak/images`` because the archived Python implementation predates the
SQLite asset table used by the Go server.  The store keeps the in-memory
structures needed by the image matcher and record assembler.
"""

import os
import sqlite3
from pathlib import Path

from data_store import IMAGE_EXTS, ROOT, DataStore, log


class SQLiteStore(DataStore):
    def __init__(self, root=ROOT, *, db_path=None, log_fn=log, url_prefix=""):
        self.db_path = Path(db_path) if db_path else Path(root) / "src" / "db" / "summonerswar.db"
        if not self.db_path.is_file():
            raise FileNotFoundError(
                f"SQLite database not found: {self.db_path}. "
                "Run: python3 tools/build_sqlite.py"
            )
        super().__init__(root, log_fn=log_fn, url_prefix=url_prefix)

    def _connect(self):
        return sqlite3.connect(f"file:{self.db_path.as_posix()}?mode=ro", uri=True)

    def _load_metadata(self):
        conn = self._connect()
        try:
            rows = conn.execute(
                """
                SELECT id, name, element, family_name, family_id, natural_stars,
                       image_filename, base_hp, base_attack, base_defense,
                       base_speed, crit_rate, leader_skill_attribute,
                       leader_skill_amount, leader_skill_area,
                       community_rune_set, community_builds
                FROM monsters
                """
            ).fetchall()
        finally:
            conn.close()
        metas = {}
        for row in rows:
            summary = []
            if row[15] is not None or row[16] is not None:
                summary.append(
                    {
                        "top_rune_set": row[15],
                        "total_builds_analyzed": row[16] or 0,
                    }
                )
            metas[row[0]] = {
                "id": row[0],
                "name": row[1],
                "element": row[2],
                "family_name": row[3],
                "family_id": row[4],
                "natural_stars": row[5],
                "image_filename": row[6],
                "base_hp": row[7],
                "base_attack": row[8],
                "base_defense": row[9],
                "base_speed": row[10],
                "crit_rate": row[11],
                "leader_skill_attribute": row[12],
                "leader_skill_amount": row[13],
                "leader_skill_area": row[14],
                "monster_community_summary": summary,
                "tags": [],
            }
        return metas

    def _load_stats(self):
        conn = self._connect()
        try:
            rows = conn.execute(
                """
                SELECT monster_id, pick_count, win_count, ban_count, lead_count,
                       pick_rate, win_rate, ban_rate, lead_rate
                FROM monster_stats
                """
            ).fetchall()
        finally:
            conn.close()
        stats = {}
        for row in rows:
            stats[row[0]] = {
                "pick_count": row[1],
                "win_count": row[2],
                "ban_count": row[3],
                "lead_count": row[4],
                "pick_rate": row[5],
                "win_rate": row[6],
                "ban_rate": row[7],
                "lead_rate": row[8],
            }
        return stats

    def _load_base_stats(self):
        # Base stats are already merged into the monsters table.
        return {}

    def _load_tags(self):
        conn = self._connect()
        try:
            rows = conn.execute(
                "SELECT monster_id, tag FROM monster_tags ORDER BY monster_id, tag"
            ).fetchall()
        finally:
            conn.close()
        tags = {}
        for monster_id, tag in rows:
            tags.setdefault(monster_id, []).append(tag)
        return tags

    def _load_nightmare(self, monster_id: int):
        cached = self.nightmare.get(monster_id)
        if cached is not None:
            return cached[1]
        conn = self._connect()
        try:
            rows = conn.execute(
                """
                SELECT opponent1_monster_id, opponent2_monster_id,
                       win_rate, win_total, pick_total
                FROM nightmare_picks
                WHERE monster_id = ?
                ORDER BY pick_total DESC, win_total DESC
                """,
                (monster_id,),
            ).fetchall()
        finally:
            conn.close()
        data = [
            {
                "opponent1_monster_id": row[0],
                "opponent2_monster_id": row[1],
                "win_rate": row[2],
                "win_total": row[3],
                "pick_total": row[4],
            }
            for row in rows
        ]
        self.nightmare[monster_id] = (0, data)
        return data

    def compute_signature(self):
        items = []
        try:
            st = self.db_path.stat()
            items.append(("db", self.db_path.name, st.st_mtime_ns, st.st_size))
        except OSError:
            pass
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

    def status(self):
        out = super().status()
        out["database"] = self.db_path.name
        return out
