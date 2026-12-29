import os
import shutil
import sys
import tempfile
import unittest
from pathlib import Path

from PIL import Image

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from data_store import DataStore  # noqa: E402


class DynamicIndexTest(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = Path(tempfile.mkdtemp(prefix="sw-lookup-test-"))
        for name in ("monsters", "nightmare"):
            os.symlink(ROOT / "bak" / name, self.tmp / name)
        for name in (
            "monsters.json",
            "get_top_monsters_by_stat.json",
            "monster_base_stats.json",
            "monster_tags.json",
        ):
            os.symlink(ROOT / "bak" / name, self.tmp / name)
        (self.tmp / "images").mkdir()
        shutil.copy(ROOT / "bak" / "images" / "20511.png", self.tmp / "images" / "20511.png")
        self.store = DataStore(self.tmp)
        self.store.last_check = 0.0

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp, ignore_errors=True)

    def test_missing_icon_uses_placeholder_and_is_not_matched(self) -> None:
        record = self.store.build_record(20505, embed="none")
        self.assertFalse(record["image_available"])
        self.assertFalse(record["image"]["available"])
        self.assertEqual(record["image"]["url"], "/static/placeholder.svg")
        self.assertGreaterEqual(self.store.status()["missing_icons"], 1)

        with Image.open(ROOT / "bak" / "images" / "20505.png") as raw:
            query = raw.convert("RGB")
        result = self.store.search_image(query, top_k=5)
        self.assertNotIn(20505, [c.monster_id for c in result.candidates])

    def test_new_icon_is_picked_up_after_reload(self) -> None:
        record = self.store.build_record(20505, embed="none")
        self.assertEqual(record["image"]["url"], "/static/placeholder.svg")

        shutil.copy(ROOT / "bak" / "images" / "20505.png", self.tmp / "images" / "20505.png")
        self.store.last_check = 0.0
        changed = self.store.ensure_fresh()
        self.assertTrue(changed)

        record = self.store.build_record(20505, embed="none")
        self.assertTrue(record["image_available"])
        self.assertEqual(record["image"]["url"], "/images/20505.png")

        with Image.open(ROOT / "bak" / "images" / "20505.png") as raw:
            query = raw.convert("RGB").resize((64, 64), Image.LANCZOS)
        result = self.store.search_image(query, top_k=5)
        self.assertEqual(result.candidates[0].monster_id, 20505)


if __name__ == "__main__":
    unittest.main()
