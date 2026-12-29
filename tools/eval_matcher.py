#!/usr/bin/env python3
"""Reproduce the image-matching accuracy table from README.md.

Run with the project's Python runtime:
    PYTHON=.venv/bin/python python3 tools/eval_matcher.py
or simply:
    /path/to/python3 tools/eval_matcher.py
"""

import io
import random
import sys
import time
from pathlib import Path

from PIL import Image, ImageEnhance, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from data_store import DataStore  # noqa: E402


def augment(im: Image.Image, kind: str, rng: random.Random) -> Image.Image:
    w, h = im.size
    if kind == "resize":
        side = rng.choice([24, 32, 48, 64, 80, 96, 128, 160, 224, 256, 300])
        return im.resize((side, side), rng.choice([Image.LANCZOS, Image.BICUBIC, Image.BILINEAR]))
    if kind == "blur":
        side = rng.choice([32, 48, 64, 96, 128, 200])
        return im.resize((side, side), Image.LANCZOS).filter(
            ImageFilter.GaussianBlur(rng.uniform(0.4, 2.5))
        )
    if kind == "jpeg":
        side = rng.choice([32, 48, 64, 96, 128, 200])
        buf = io.BytesIO()
        im.resize((side, side), Image.LANCZOS).save(
            buf, "JPEG", quality=rng.choice([10, 20, 35, 50, 70, 85])
        )
        buf.seek(0)
        return Image.open(buf).convert("RGB")
    if kind == "crop":
        frac = rng.choice([0.70, 0.75, 0.80, 0.90, 0.95])
        side = max(8, int(round(min(w, h) * frac)))
        x = (w - side) // 2
        y = (h - side) // 2
        return im.crop((x, y, x + side, y + side)).resize(
            (rng.choice([40, 64, 100, 160]),) * 2, Image.LANCZOS
        )
    if kind == "pad":
        frac = rng.choice([0.05, 0.10, 0.20, 0.30])
        bg = rng.choice([(255, 255, 255), (0, 0, 0), (128, 128, 128)])
        nw, nh = int(w * (1 + 2 * frac)), int(h * (1 + 2 * frac))
        canvas = Image.new("RGB", (nw, nh), bg)
        canvas.paste(im, (int(w * frac), int(h * frac)))
        return canvas.resize((rng.choice([64, 100, 160]),) * 2, Image.LANCZOS)
    if kind == "bright":
        out = ImageEnhance.Brightness(im).enhance(rng.uniform(0.7, 1.3))
        out = ImageEnhance.Contrast(out).enhance(rng.uniform(0.8, 1.2))
        return out.resize((rng.choice([48, 64, 100, 160]),) * 2, Image.LANCZOS)
    if kind == "combo":
        side = rng.choice([24, 32, 48, 64, 96])
        out = im.resize((side, side), Image.LANCZOS).filter(
            ImageFilter.GaussianBlur(rng.uniform(0.3, 2.0))
        )
        out = ImageEnhance.Brightness(out).enhance(rng.uniform(0.75, 1.25))
        buf = io.BytesIO()
        out.save(buf, "JPEG", quality=rng.choice([15, 25, 35, 50, 70]))
        buf.seek(0)
        return Image.open(buf).convert("RGB")
    if kind == "blur-hard":
        side = rng.choice([24, 32, 48, 64, 100])
        return im.resize((side, side), Image.LANCZOS).filter(
            ImageFilter.GaussianBlur(rng.uniform(1.5, 4.0))
        )
    if kind == "combo-hard":
        side = rng.choice([16, 24, 32, 48, 64])
        out = im.resize((side, side), Image.LANCZOS).filter(
            ImageFilter.GaussianBlur(rng.uniform(0.5, 3.0))
        )
        out = ImageEnhance.Brightness(out).enhance(rng.uniform(0.6, 1.3))
        out = ImageEnhance.Contrast(out).enhance(rng.uniform(0.6, 1.3))
        buf = io.BytesIO()
        out.save(buf, "JPEG", quality=rng.choice([10, 20, 30, 45, 60]))
        buf.seek(0)
        return Image.open(buf).convert("RGB")
    raise ValueError(kind)


def main() -> int:
    rng = random.Random(20241111)
    store = DataStore(ROOT)
    ids = sorted(store.images)
    sample = rng.sample(ids, min(250, len(ids)))
    kinds = [
        "resize",
        "blur",
        "jpeg",
        "crop",
        "pad",
        "bright",
        "combo",
        "blur-hard",
        "combo-hard",
    ]
    print(f"dataset: {len(ids)} icons, sample: {len(sample)}\n")
    print(f"{'transform':12s} {'top-1':>6s} {'top-5':>6s} {'avg ms':>7s}")
    print("-" * 36)
    for kind in kinds:
        correct = 0
        top5 = 0
        elapsed = 0.0
        for monster_id in sample:
            path = store.images[monster_id]
            with Image.open(path) as raw:
                base = raw.convert("RGB")
            query = augment(base, kind, rng)
            started = time.perf_counter()
            result = store.search_image(query, top_k=5)
            elapsed += (time.perf_counter() - started) * 1000
            ranked = [c.monster_id for c in result.candidates]
            correct += bool(ranked and ranked[0] == monster_id)
            top5 += monster_id in ranked[:5]
        print(
            f"{kind:12s} {correct / len(sample):6.3f} {top5 / len(sample):6.3f} "
            f"{elapsed / len(sample):7.2f}"
        )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
