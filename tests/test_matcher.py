import io
import sys
import unittest
from pathlib import Path

from PIL import Image, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from data_store import DataStore  # noqa: E402


def load_rgb(monster_id: int) -> Image.Image:
    path = ROOT / "bak" / "images" / f"{monster_id}.png"
    with Image.open(path) as raw:
        return raw.convert("RGB")


class MatcherAccuracyTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.store = DataStore(ROOT)
        cls.sample_ids = [20505, 20511, 35913, 31315, 13812, 16811, 23114, 32213]

    def assert_matches(self, query: Image.Image, expected_id: int) -> None:
        result = self.store.search_image(query, top_k=5)
        self.assertTrue(result.candidates)
        self.assertEqual(
            result.candidates[0].monster_id,
            expected_id,
            msg=f"expected {expected_id}, got "
            f"{[(c.monster_id, round(c.score, 4)) for c in result.candidates]}",
        )
        self.assertGreater(result.candidates[0].colour_score, 0.7)

    def test_exact(self) -> None:
        for mid in self.sample_ids:
            self.assert_matches(load_rgb(mid), mid)

    def test_resized(self) -> None:
        for mid, side in zip(self.sample_ids, [24, 32, 48, 64, 96, 160, 224, 300]):
            query = load_rgb(mid).resize((side, side), Image.LANCZOS)
            self.assert_matches(query, mid)

    def test_blurred(self) -> None:
        for mid, sigma in zip(self.sample_ids, [0.6, 1.0, 1.4, 1.8, 2.2, 2.6, 3.0, 3.5]):
            query = load_rgb(mid).resize((72, 72), Image.LANCZOS).filter(
                ImageFilter.GaussianBlur(sigma)
            )
            self.assert_matches(query, mid)

    def test_jpeg(self) -> None:
        for mid, quality in zip(self.sample_ids, [15, 25, 35, 45, 55, 65, 75, 85]):
            buf = io.BytesIO()
            load_rgb(mid).resize((64, 64), Image.LANCZOS).save(buf, "JPEG", quality=quality)
            buf.seek(0)
            with Image.open(buf) as raw:
                self.assert_matches(raw.convert("RGB"), mid)

    def test_padded(self) -> None:
        for mid, frac, color in zip(
            self.sample_ids,
            [0.05, 0.10, 0.15, 0.20, 0.25, 0.30, 0.15, 0.20],
            [(255, 255, 255), (0, 0, 0), (128, 128, 128), (30, 30, 30)] * 2,
        ):
            base = load_rgb(mid)
            w, h = base.size
            canvas = Image.new("RGB", (int(w * (1 + 2 * frac)), int(h * (1 + 2 * frac))), color)
            canvas.paste(base, (int(w * frac), int(h * frac)))
            self.assert_matches(canvas, mid)

    def test_cropped(self) -> None:
        for mid, frac in zip(self.sample_ids, [0.70, 0.75, 0.80, 0.85, 0.90, 0.95, 0.80, 0.90]):
            base = load_rgb(mid)
            side = int(round(min(base.size) * frac))
            left = (base.width - side) // 2
            top = (base.height - side) // 2
            crop = base.crop((left, top, left + side, top + side))
            self.assert_matches(crop, mid)

    def test_combined_degradation(self) -> None:
        for mid, side in zip(self.sample_ids, [24, 32, 40, 48, 56, 64, 80, 96]):
            query = load_rgb(mid).resize((side, side), Image.LANCZOS).filter(
                ImageFilter.GaussianBlur(1.1)
            )
            buf = io.BytesIO()
            query.save(buf, "JPEG", quality=35)
            buf.seek(0)
            with Image.open(buf) as raw:
                self.assert_matches(raw.convert("RGB"), mid)

    def test_non_monster_images_are_not_verified(self) -> None:
        import numpy as np

        noise = Image.fromarray(
            np.random.RandomState(7).randint(0, 256, (100, 100, 3), dtype=np.uint8)
        )
        gradient = Image.new("RGB", (100, 100))
        pixels = gradient.load()
        for y in range(100):
            for x in range(100):
                pixels[x, y] = (x * 2, y * 2, x + y)
        for query in (noise, gradient):
            result = self.store.search_image(query, top_k=5)
            self.assertFalse(result.verified)
            self.assertLess(result.candidates[0].verify_hash_score, 0.65)

    def test_duplicate_icon_group(self) -> None:
        query = load_rgb(1000102)
        result = self.store.search_image(query, top_k=5)
        ids = {c.monster_id for c in result.candidates}
        self.assertIn(1000102, ids)
        self.assertIn(1000112, ids)
        self.assertTrue(result.ambiguous)
        self.assertTrue(any(c.same_icon for c in result.candidates))


if __name__ == "__main__":
    unittest.main()
