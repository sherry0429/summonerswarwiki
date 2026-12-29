#!/usr/bin/env python3
"""Build ``monster_base_stats.json`` from the public Swarfarm bestiary API.

The runtime never calls the network: this script is only needed when the local
``monsters/`` catalogue changes and the base-stat enrichment has to be
regenerated.  Local monster ids are matched against Swarfarm's ``com2us_id``.

Usage:
    python3 tools/fetch_base_stats.py
    python3 tools/fetch_base_stats.py --out monster_base_stats.json
"""

import argparse
import json
import time
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DATA_DIR = ROOT / "bak" if (ROOT / "bak").is_dir() else ROOT
API_URL = "https://swarfarm.com/api/v2/monsters/"
USER_AGENT = "summonerswarwiki-local/1.0"
FIELDS = ("natural_stars", "base_hp", "base_attack", "base_defense", "base_speed", "crit_rate")


def fetch_bestiary(delay: float) -> dict:
    monsters = {}
    url = f"{API_URL}?limit=100&page=1"
    while url:
        request = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
        with urllib.request.urlopen(request, timeout=30) as response:
            payload = json.load(response)
        for monster in payload.get("results", []):
            com2us_id = monster.get("com2us_id")
            if com2us_id is not None:
                monsters[int(com2us_id)] = monster
        url = payload.get("next")
        if url:
            time.sleep(delay)
    return monsters


def local_ids() -> set:
    ids = set()
    files = sorted((DATA_DIR / "monsters").glob("*.json"))
    base = DATA_DIR / "monsters.json"
    if base.is_file():
        files.append(base)
    for path in files:
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except Exception:
            continue
        if isinstance(data, dict):
            for key in ("data", "result", "rows", "monsters", "items"):
                if isinstance(data.get(key), list):
                    data = data[key]
                    break
        if not isinstance(data, list):
            continue
        for monster in data:
            if not isinstance(monster, dict):
                continue
            try:
                ids.add(int(monster.get("id", monster.get("monster_id"))))
            except (TypeError, ValueError):
                continue
    return ids


def build_rows(bestiary: dict, ids: set) -> list:
    rows = []
    for monster_id in sorted(ids):
        source = bestiary.get(monster_id)
        if not source:
            continue
        rows.append(
            {
                "id": monster_id,
                "natural_stars": source.get("natural_stars"),
                "base_hp": source.get("base_hp"),
                "base_attack": source.get("base_attack"),
                "base_defense": source.get("base_defense"),
                "base_speed": source.get("speed"),
                "crit_rate": source.get("crit_rate"),
            }
        )
    return rows


def main() -> int:
    parser = argparse.ArgumentParser(description="Build monster_base_stats.json from Swarfarm")
    parser.add_argument("--out", default=str(DATA_DIR / "monster_base_stats.json"))
    parser.add_argument("--delay", type=float, default=0.15, help="delay between API pages")
    args = parser.parse_args()

    ids = local_ids()
    print(f"local monsters: {len(ids)}")
    bestiary = fetch_bestiary(max(0.0, args.delay))
    print(f"swarfarm monsters: {len(bestiary)}")

    rows = build_rows(bestiary, ids)
    missing = sorted(ids - {row["id"] for row in rows})
    output = Path(args.out)
    output.write_text(
        json.dumps(rows, ensure_ascii=False, separators=(",", ":")) + "\n",
        encoding="utf-8",
    )
    print(f"wrote {len(rows)} rows to {output}")
    if missing:
        print(f"no Swarfarm match for: {', '.join(map(str, missing))}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
