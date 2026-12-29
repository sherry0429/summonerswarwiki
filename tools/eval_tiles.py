#!/usr/bin/env python3
"""Evaluate image search on real PvP monster-card crops.

Usage:
    python3 tools/eval_tiles.py [DIR]

DIR must contain the card images and a ``manifest.json`` mapping
``filename -> expected monster_id``.  The default is
``tests/fixtures/tiles`` (9 cards cut from two 2772x1280 PvP screenshots).

For each card the script prints the top-1, the colour score, the per-crop pHash
score and whether the old gate (score >= 0.55 and verify_hash >= 0.65) and the
new tile-aware gate accept it.  It exits non-zero if any card is misranked or
rejected by the new gate.
"""

import json
import sys
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from data_store import DataStore  # noqa: E402

OLD_VERIFY_THRESHOLD = 0.65
MIN_SCORE = 0.55


def main(argv):
    fixture_dir = Path(argv[1]) if len(argv) > 1 else ROOT / "tests" / "fixtures" / "tiles"
    manifest = json.loads((fixture_dir / "manifest.json").read_text(encoding="utf-8"))

    store = DataStore(ROOT)
    rows = []
    for name, expected in sorted(manifest.items()):
        with Image.open(fixture_dir / name) as raw:
            result = store.search_card(raw.convert("RGB"), top_k=5)
        best = result.best
        old_ok = bool(
            best
            and best.score >= MIN_SCORE
            and best.verify_hash_score >= OLD_VERIFY_THRESHOLD
        )
        rows.append((name, expected, best, result, old_ok))

    print(
        "%-14s %-13s %-13s %-11s %7s %8s  %-10s %-9s  %s"
        % ("card", "expected", "top1", "element", "score", "verify", "old", "new", "mode")
    )
    print("-" * 88)
    for name, expected, best, result, old_ok in rows:
        top1 = best.monster_id if best else None
        name_of = lambda mid: store.metas.get(mid, {}).get("name") or "-"
        print(
            "%-14s %-13s %-13s %-11s %7.3f %8.3f  %-10s %-9s  %s"
            % (
                name,
                "%s %s" % (expected, name_of(expected)),
                "%s %s" % (top1, name_of(top1)),
                result.tile_metrics.get("element_hint") or "-",
                best.score if best else 0.0,
                best.verify_hash_score if best else 0.0,
                "PASS" if old_ok else "REJECT",
                "PASS" if (result.tile and result.verified) else "REJECT",
                "tile" if result.tile else "-",
            )
        )

    total = len(rows)
    old_pass = sum(1 for row in rows if row[4])
    new_pass = sum(1 for row in rows if row[3].tile and row[3].verified)
    top1_ok = sum(1 for row in rows if row[2] and row[2].monster_id == row[1])
    print("-" * 88)
    print(
        "top1 %d/%d | old verified %d/%d (%.0f%%) | new verified %d/%d (%.0f%%)"
        % (top1_ok, total, old_pass, total, 100.0 * old_pass / total,
           new_pass, total, 100.0 * new_pass / total)
    )
    return 0 if top1_ok == total and new_pass == total else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
