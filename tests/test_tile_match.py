import json
import sys
import unittest
from pathlib import Path

from PIL import Image, ImageDraw

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from data_store import DataStore  # noqa: E402
from matcher import detect_monster_tile  # noqa: E402

FIXTURES = Path(__file__).resolve().parent / "fixtures" / "tiles"
ELEMENT_HINT = {
    "Fire": "Fire",
    "Water": "Water",
    "Wind": "Wind",
    "Light": "Light",
    "Dark": "Dark",
}


class MonsterTileMatchTest(unittest.TestCase):
    """Regression tests for the PvP monster-card queries.

    The fixtures are 195x195 crops of the opponent pick cards: gold rounded
    frame, magenta star row, level "40" and the element badge.  A card must be
    matched element-first: the badge picks the element, then the art ranking
    runs inside that element only.
    """

    @classmethod
    def setUpClass(cls) -> None:
        cls.store = DataStore(ROOT)
        with (FIXTURES / "manifest.json").open(encoding="utf-8") as fh:
            cls.manifest = json.load(fh)

    def test_every_tile_is_detected(self) -> None:
        for name in self.manifest:
            with Image.open(FIXTURES / name) as raw:
                detected, metrics = detect_monster_tile(raw.convert("RGB"))
            self.assertTrue(detected, msg=f"{name}: {metrics}")

    def test_tiles_are_verified_as_the_right_monster(self) -> None:
        for name, expected in sorted(self.manifest.items()):
            with Image.open(FIXTURES / name) as raw:
                result = self.store.search_card(raw.convert("RGB"), top_k=5)
            self.assertTrue(result.tile, msg=name)
            self.assertTrue(result.verified, msg=name)
            self.assertTrue(result.candidates, msg=name)
            self.assertEqual(
                result.candidates[0].monster_id,
                expected,
                msg=f"{name}: got "
                f"{[(c.monster_id, round(c.score, 3)) for c in result.candidates]}",
            )
            expected_element = self.store.metas[expected].get("element")
            self.assertEqual(
                result.tile_metrics.get("element_hint"),
                ELEMENT_HINT.get(expected_element),
                msg=f"{name}: badge hint for {expected_element}",
            )

    def test_element_first_fixes_wind_light_confusion(self) -> None:
        # t2_3 is Shahat (Wind): yellow badge.  Without the element filter the
        # art alone ranks Ahmed (Light) first; the card flow must return Shahat.
        with Image.open(FIXTURES / "t2_3.png") as raw:
            image = raw.convert("RGB")
        unfiltered = self.store.search_image(image, top_k=3)
        self.assertEqual(unfiltered.candidates[0].monster_id, 28014)
        filtered = self.store.search_card(image, top_k=3)
        self.assertEqual(filtered.candidates[0].monster_id, 28013)
        self.assertEqual(filtered.tile_metrics.get("element_hint"), "Wind")

    def test_element_index_groups_icons(self) -> None:
        elements = self.store.element_ids
        self.assertEqual(
            set(elements), {"Water", "Fire", "Wind", "Light", "Dark"}
        )
        self.assertIn(28013, elements["Wind"])
        self.assertIn(28014, elements["Light"])
        self.assertIn(35915, elements["Dark"])
        self.assertIn(13812, elements["Fire"])
        self.assertIn(16811, elements["Water"])

    def test_light_badge_is_read_as_light_not_wind(self) -> None:
        with Image.open(FIXTURES / "t1_1.png") as raw:  # Wind card
            image = raw.convert("RGB")
        detected, metrics = detect_monster_tile(image)
        self.assertTrue(detected)
        self.assertEqual(metrics.get("element_hint"), "Wind")

        # Replace the yellow badge with a white/silver one.  Light is the only
        # desaturated badge, so it must not be merged into Wind.
        w, h = image.size
        draw = ImageDraw.Draw(image)
        draw.rectangle(
            [int(w * 0.07), int(h * 0.72), int(w * 0.27), int(h * 0.93)],
            fill=(232, 232, 226),
        )
        detected, metrics = detect_monster_tile(image)
        self.assertTrue(detected)
        self.assertEqual(metrics.get("element_hint"), "Light")

    def test_whole_screenshot_is_not_mistaken_for_a_tile(self) -> None:
        # 16:9 canvas: the aspect check alone must reject it, even though it
        # contains several real cards.
        canvas = Image.new("RGB", (640, 360), (30, 22, 13))
        with Image.open(FIXTURES / "t2_0.png") as raw:
            canvas.paste(raw.convert("RGB").resize((160, 160)), (40, 100))
            canvas.paste(raw.convert("RGB").resize((160, 160)), (400, 100))
        detected, _ = detect_monster_tile(canvas)
        self.assertFalse(detected)


if __name__ == "__main__":
    unittest.main()
