"""Robust icon fingerprinting and matching for Summoners War monster icons.

The matcher is designed for queries that differ from the stored 100x100 icons in
size, JPEG quality, mild blur, brightness/contrast, and small crops or padding.

Fingerprint
-----------
For each icon we store five colour-layout descriptors taken from nested centre
crops (100 %, 90 %, 80 %, 70 %, 60 % of the icon) plus a 63-bit perceptual hash
of the full icon.

* Colour layout: the crop is resized to 32x32, slightly blurred, converted to
  a luminance + two opponent-colour channels, and standardised per vector.  Two
  vectors are compared with a normalised correlation (a dot product), which is
  invariant to brightness/contrast changes.
* Perceptual hash: a 32x32 DCT, keeping the low-frequency 8x8 block (DC
  removed) and thresholding at the median.  This is robust to blur and JPEG
  noise but not to framing changes, which is why it only contributes 10 %.

Search compares *all* stored crops with *all* query crops and takes the best
pair.  That makes the fingerprint tolerant of both zoomed-in crops and images
that contain padding around the icon.  Uniform borders (white/black/any solid
colour) are trimmed before cropping.

In-game avatar tiles
--------------------
Queries produced by game clients are often not clean icons but the 195x195
``monster card`` used by the PvP pick screen: a gold rounded frame, a row of
magenta stars across the top, a level number in the bottom-right corner and an
element badge in the bottom-left corner.  Those overlays cover roughly a third
of the art and depress the per-crop pHash score even when the correct icon is
found (observed 0.49-0.75 instead of the usual 0.87-1.00).  Such queries are
detected with :func:`detect_monster_tile`; for them the structural gate is
skipped because the tile itself already proves that the image is a monster
icon, and the colour ranking is what decides the answer.
"""

import hashlib
import math
import os
import time
from pathlib import Path
from typing import Any, Callable, Dict, Iterable, List, Mapping, Optional, Set, Tuple, Union

import numpy as np
from PIL import Image, ImageFilter, ImageOps

CANON = 32
CROPS = (1.0, 0.9, 0.8, 0.7, 0.6)
HASH_WEIGHT = 0.10
FEATURE_DIM = CANON * CANON * 3
# A candidate must clear this structural (per-crop pHash) gate before the
# response is marked as a verified match.  Non-monster images usually stay
# below ~0.62, while real icons are >= ~0.87 even after resize/JPEG/crop/pad.
VERIFY_HASH_THRESHOLD = 0.65
MIN_MATCH_SCORE = 0.55

# In-game monster card detection.  A card is a roughly square image with a thin
# gold frame, a magenta star strip in the upper part and a level/element badge
# at the bottom.  The thresholds were checked against all 2016 icons (0 false
# positives) and against the two real PvP screenshots (correctly rejected as a
# whole).
TILE_ASPECT_MIN = 0.75
TILE_BAND_DENSITY_MIN = 0.17
TILE_BAND_DENSITY_MAX = 0.26
TILE_BAND_SPAN_MIN = 0.58
TILE_BAND_SPAN_MAX = 0.78
TILE_FRAME_STD_MAX = 0.18

# ---------------------------------------------------------------------------
# Small image helpers
# ---------------------------------------------------------------------------


def to_rgb(im: Image.Image) -> Image.Image:
    """EXIF-correct, alpha-composited RGB image."""
    try:
        im = ImageOps.exif_transpose(im)
    except Exception:
        # Broken/missing EXIF must never make a valid image unusable.
        pass
    if im.mode in ("RGBA", "LA") or (im.mode == "P" and "transparency" in im.info):
        im = im.convert("RGBA")
        bg = Image.new("RGB", im.size, (255, 255, 255))
        bg.paste(im, mask=im.getchannel("A"))
        return bg
    return im.convert("RGB")


def center_square(im: Image.Image) -> Image.Image:
    w, h = im.size
    side = min(w, h)
    if side <= 0:
        raise ValueError("empty image")
    left = (w - side) // 2
    top = (h - side) // 2
    return im.crop((left, top, left + side, top + side))


def crop_fraction(im: Image.Image, frac: float) -> Image.Image:
    """Centre crop of a square image; ``frac`` is the side length fraction."""
    w, h = im.size
    side = max(8, int(round(min(w, h) * frac)))
    side = min(side, min(w, h))
    left = (w - side) // 2
    top = (h - side) // 2
    return im.crop((left, top, left + side, top + side))


def trim_uniform_border(im: Image.Image, tol: int = 16, ratio: float = 0.98) -> Image.Image:
    """Remove solid-colour borders added around an icon.

    Only rows/columns that are almost entirely equal to the median corner
    colour are removed.  If nothing can safely be removed the original image is
    returned unchanged.
    """
    a = np.asarray(im, dtype=np.int16)
    h, w, _ = a.shape
    if h < 8 or w < 8:
        return im

    patch = max(1, min(h, w) // 50)
    corners = np.concatenate(
        [
            a[:patch, :patch].reshape(-1, 3),
            a[:patch, -patch:].reshape(-1, 3),
            a[-patch:, :patch].reshape(-1, 3),
            a[-patch:, -patch:].reshape(-1, 3),
        ]
    )
    bg = np.median(corners, axis=0)
    near_bg = np.abs(a - bg).max(axis=2) <= tol

    row_ok = near_bg.mean(axis=1) >= ratio
    col_ok = near_bg.mean(axis=0) >= ratio

    def span(ok):
        idx = np.where(~ok)[0]
        if len(idx) == 0:
            return 0, len(ok) - 1, False
        return int(idx[0]), int(idx[-1]), True

    y0, y1, has_rows = span(row_ok)
    x0, x1, has_cols = span(col_ok)
    if not (has_rows or has_cols):
        return im
    # Never trim away more than 90 % of a dimension.
    if y1 - y0 + 1 < max(8, int(h * 0.1)) or x1 - x0 + 1 < max(8, int(w * 0.1)):
        return im
    if (x0, y0, x1 + 1, y1 + 1) == (0, 0, w, h):
        return im
    return im.crop((x0, y0, x1 + 1, y1 + 1))


def _magenta_mask(a: np.ndarray) -> np.ndarray:
    """Pixels matching the magenta 5/6-star strip of a monster card."""
    r, g, b = a[:, :, 0], a[:, :, 1], a[:, :, 2]
    return (r > 0.28) & (b > 0.24) & ((r - g) > 0.18) & ((b - g) > 0.14)


def _badge_element_hint(a: np.ndarray):
    """Read the element badge in the bottom-left corner of a monster card.

    Returns ``(hint, hue, saturation)`` where hint is ``Fire`` / ``Water`` /
    ``Wind`` / ``Light`` / ``Dark`` (or ``None`` when the badge cannot be
    read).  Wind is the yellow badge, Light is the white/silver one; they are
    visibly different and must not be merged.

    The classifier uses the 75th percentile of saturation instead of a plain
    average, so a slightly shifted crop that also contains pale card art still
    reads the saturated badge fill correctly.
    """
    sub = a[int(96 * 0.71):int(96 * 0.94), int(96 * 0.06):int(96 * 0.28)]
    if sub.size == 0:
        return None, None, None
    hi = sub.max(axis=2)
    lo = sub.min(axis=2)
    sat = (hi - lo) / np.maximum(hi, 1e-6)
    bright = hi > 0.22
    if int(bright.sum()) < 30:
        return None, None, None

    sat_p75 = float(np.percentile(sat[bright], 75))
    # White/silver badge: even the most saturated part of the box is pale.
    if sat_p75 < 0.35:
        return "Light", None, round(sat_p75, 2)

    sel = bright & (sat >= max(0.40, sat_p75))
    px = sub[sel]
    if len(px) < 20:
        return None, None, None
    hi = px.max(axis=1)
    diff = hi - px.min(axis=1)
    ok = diff > 1e-6
    if int(ok.sum()) < 20:
        return None, None, None
    r, g, b = px[ok, 0], px[ok, 1], px[ok, 2]
    d = diff[ok]
    mx = hi[ok]
    hue = np.where(
        mx == r, 60.0 * (((g - b) / d) % 6.0),
        np.where(mx == g, 60.0 * ((b - r) / d + 2.0), 60.0 * ((r - g) / d + 4.0)),
    ) % 360.0
    rad = np.deg2rad(hue)
    H = float(np.rad2deg(np.arctan2(np.sin(rad).mean(), np.cos(rad).mean())) % 360.0)

    if H < 30.0 or H >= 330.0:
        hint = "Fire"
    elif H < 170.0:
        hint = "Wind"
    elif H < 255.0:
        hint = "Water"
    else:
        hint = "Dark"
    return hint, round(H, 1), round(sat_p75, 2)


def detect_monster_tile(im: Image.Image) -> Tuple[bool, Dict[str, float]]:
    """Detect the PvP "monster card" frame used by Summoners War clients.

    Returns ``(detected, metrics)``.  The detector is intentionally cheap and
    looks for three independent pieces of UI furniture:

    * a square-ish canvas (the card is always drawn as a square);
    * a dense, wide magenta strip near the top (the 5/6 star row);
    * a thin, low-variance gold frame around the edges.

    Natural icons may contain magenta art as well, so all three conditions are
    required.  The result is used only to relax the structural gate; ranking
    still uses the regular colour fingerprint.
    """
    w, h = im.size
    if w < 24 or h < 24:
        return False, {}
    if min(w, h) / float(max(w, h)) < TILE_ASPECT_MIN:
        return False, {}

    try:
        a = np.asarray(
            to_rgb(im).resize((96, 96), Image.LANCZOS), dtype=np.float32
        ) / 255.0
    except Exception:
        return False, {}
    if float(a.std()) < 0.04:  # flat colour: not a card
        return False, {}

    magenta = _magenta_mask(a)
    band_h = int(round(96 * 0.24))
    best_density = 0.0
    best_span = 0.0
    best_y = 0
    for y in range(int(96 * 0.02), int(96 * 0.45) - band_h + 1, 2):
        band = magenta[y:y + band_h]
        span = float((band.mean(axis=0) > 0.10).mean())
        if span < 0.5:
            continue
        density = float(band.mean())
        if density * span > best_density * best_span:
            best_density, best_span, best_y = density, span, y

    # The frame is a narrow, uniform strip just inside the edge.
    strips = (
        a[2:6, 8:88].reshape(-1, 3),
        a[-6:-2, 8:88].reshape(-1, 3),
        a[8:88, 2:6].reshape(-1, 3),
        a[8:88, -6:-2].reshape(-1, 3),
    )
    frame_std = max(float(s.std(axis=0).mean()) for s in strips)

    detected = (
        TILE_BAND_DENSITY_MIN <= best_density <= TILE_BAND_DENSITY_MAX
        and TILE_BAND_SPAN_MIN <= best_span <= TILE_BAND_SPAN_MAX
        and frame_std < TILE_FRAME_STD_MAX
        and best_density < 0.60  # a solid magenta image is not a card
    )
    hint = hue = sat = None
    if detected:
        hint, hue, sat = _badge_element_hint(a)

    metrics = {
        "band_density": round(best_density, 4),
        "band_span": round(best_span, 4),
        "band_y": best_y,
        "frame_std": round(frame_std, 4),
        "element_hint": hint,
        "badge_hue": hue,
        "badge_sat": sat,
    }
    return bool(detected), metrics


# ---------------------------------------------------------------------------
# Fingerprint primitives
# ---------------------------------------------------------------------------


def _dct_matrix(n: int) -> np.ndarray:
    mat = np.zeros((n, n), dtype=np.float64)
    for k in range(n):
        for i in range(n):
            mat[k, i] = math.cos(math.pi * (2 * i + 1) * k / (2 * n))
        mat[k, :] *= math.sqrt(1 / n if k == 0 else 2 / n)
    return mat


_DCT32 = _dct_matrix(32)


def colour_vector(im: Image.Image) -> np.ndarray:
    """Standardised luminance/opponent-colour vector of a 32x32 crop."""
    im = im.resize((CANON, CANON), Image.LANCZOS).filter(ImageFilter.GaussianBlur(0.7))
    a = np.asarray(im, dtype=np.float32) / 255.0
    r, g, b = a[:, :, 0], a[:, :, 1], a[:, :, 2]
    lum = 0.299 * r + 0.587 * g + 0.114 * b
    c1 = r - g
    c2 = (r + g) * 0.5 - b
    vec = np.stack([lum, c1, c2], axis=-1).reshape(-1)
    vec = vec - vec.mean()
    std = vec.std()
    if std < 1e-6:
        return vec
    return vec / std


def phash_vector(im: Image.Image) -> np.ndarray:
    """63-bit DCT perceptual hash as a +-1 float vector."""
    g = center_square(to_rgb(im)).convert("L").resize((32, 32), Image.LANCZOS)
    a = np.asarray(g, dtype=np.float64)
    d = _DCT32 @ a @ _DCT32.T
    low = d[:8, :8].reshape(-1)[1:]  # drop DC
    med = np.median(low)
    return np.where(low > med, 1.0, -1.0).astype(np.float32)


def _dedupe_crops(crops):
    seen = set()
    out = []
    for im in crops:
        small = im.resize((8, 8), Image.BILINEAR)
        key = (im.size, hashlib.sha1(np.asarray(small).tobytes()).digest())
        if key in seen:
            continue
        seen.add(key)
        out.append(im)
    return out


def query_fingerprint(im):
    """Return (crop colour vectors, perceptual hash) for an uploaded image.

    The candidate crops include the border-trimmed image itself, its centre
    square, and five nested centre crops.  Extra candidates are the mechanism
    that makes padded or slightly off-centre screenshots match.
    """
    rgb = to_rgb(im)
    # Huge screenshots are downscaled before analysis: it keeps memory bounded
    # and the icons in them remain large enough for a reliable fingerprint.
    max_side = max(rgb.size)
    if max_side > 1200:
        scale = 1200 / max_side
        rgb = rgb.resize((max(1, int(rgb.width * scale)), max(1, int(rgb.height * scale))), Image.LANCZOS)
    trimmed = trim_uniform_border(rgb)
    square = center_square(trimmed)
    crops = [trimmed, square]
    crops.extend(crop_fraction(square, f) for f in CROPS)
    crops = _dedupe_crops(crops)
    vectors = np.stack([colour_vector(c) for c in crops]).astype(np.float32)
    phash = phash_vector(square)
    crop_hashes = np.stack([phash_vector(c) for c in crops]).astype(np.float32)
    return vectors, phash, crop_hashes


def stored_fingerprint(path):
    """Fingerprint a stored icon file.

    Returns (5 crop colour vectors, perceptual hash, exact-content hash).
    """
    with Image.open(path) as raw:
        rgb = to_rgb(raw)
    trimmed = trim_uniform_border(rgb)
    square = center_square(trimmed)
    crops = [crop_fraction(square, f) for f in CROPS]
    vectors = np.stack([colour_vector(c) for c in crops]).astype(np.float32)
    phash = phash_vector(square)
    crop_hashes = np.stack([phash_vector(c) for c in crops]).astype(np.float32)
    content_hash = hashlib.sha1(rgb.tobytes()).hexdigest()
    return vectors, phash, content_hash, crop_hashes


# ---------------------------------------------------------------------------
# Matcher index
# ---------------------------------------------------------------------------


class Candidate(object):
    __slots__ = ("monster_id", "score", "colour_score", "hash_score",
                 "verify_hash_score", "rank", "same_icon")

    def __init__(self, monster_id, score, colour_score, hash_score,
                 verify_hash_score, rank, same_icon):
        self.monster_id = monster_id
        self.score = score
        self.colour_score = colour_score
        self.hash_score = hash_score
        self.verify_hash_score = verify_hash_score
        self.rank = rank
        self.same_icon = same_icon


class MatchResult(object):
    __slots__ = ("candidates", "ambiguous", "top_ids", "margin", "elapsed_ms",
                 "tile", "tile_metrics")

    def __init__(self, candidates, ambiguous, top_ids, margin, elapsed_ms,
                 tile=False, tile_metrics=None):
        self.candidates = candidates
        self.ambiguous = ambiguous
        self.top_ids = top_ids
        self.margin = margin
        self.elapsed_ms = elapsed_ms
        self.tile = tile
        self.tile_metrics = tile_metrics or {}

    @property
    def best(self):
        """The highest-ranked candidate, or None."""
        return self.candidates[0] if self.candidates else None

    @property
    def verified(self):
        """Whether the best candidate passed verification.

        For ordinary images this requires the per-crop pHash gate.  For an
        in-game monster card the gate is deliberately skipped: the card
        overlays (star row, level, badge, frame) lower the pHash score of a
        *correct* match to 0.36-0.75, while the detected card itself already
        proves that the query is a monster icon.  The colour score threshold
        still applies.
        """
        best = self.best
        if not best or best.score < MIN_MATCH_SCORE:
            return False
        if self.tile:
            return True
        return best.verify_hash_score >= VERIFY_HASH_THRESHOLD


class ImageMatcher:
    """In-memory fingerprint index over ``images/<monster_id>.<ext>`` files."""

    def __init__(self, images, log=None):
        self.log = log or (lambda _msg: None)
        self.errors = {}
        started = time.perf_counter()

        ids = []
        colour_blocks = []
        hashes = []
        crop_hash_blocks = []
        content_hashes = {}

        for monster_id in sorted(images):
            path = images[monster_id]
            try:
                colour, phash, content_hash, crop_hashes = stored_fingerprint(path)
            except Exception as exc:  # corrupt/partially copied file: skip it
                self.errors[monster_id] = f"{type(exc).__name__}: {exc}"
                continue
            ids.append(monster_id)
            colour_blocks.append(colour)
            hashes.append(phash)
            crop_hash_blocks.append(crop_hashes)
            content_hashes[monster_id] = content_hash

        self.ids = ids
        self.id_to_row = {mid: row for row, mid in enumerate(ids)}
        if colour_blocks:
            self.colour = np.stack(colour_blocks).astype(np.float32)  # (N, 5, 3072)
            self.phash = np.stack(hashes).astype(np.float32)  # (N, 63)
            self.flat = self.colour.reshape(len(ids) * len(CROPS), FEATURE_DIM)
            self.phash_crops = np.stack(crop_hash_blocks).astype(np.float32)  # (N, 5, 63)
            self.phash_crops_flat = self.phash_crops.reshape(len(ids) * len(CROPS), 63)
        else:
            self.colour = np.empty((0, len(CROPS), FEATURE_DIM), dtype=np.float32)
            self.phash = np.empty((0, 63), dtype=np.float32)
            self.flat = np.empty((0, FEATURE_DIM), dtype=np.float32)
            self.phash_crops = np.empty((0, len(CROPS), 63), dtype=np.float32)
            self.phash_crops_flat = np.empty((0, 63), dtype=np.float32)

        # Exact identical icons cannot be told apart by a fingerprint.  Record
        # those groups so the API can present all equally valid names.
        groups = {}
        for monster_id, digest in content_hashes.items():
            groups.setdefault(digest, []).append(monster_id)
        self.icon_groups = {}
        for members in groups.values():
            if len(members) > 1:
                tup = tuple(sorted(members))
                for mid in tup:
                    self.icon_groups[mid] = tup
        self.duplicate_groups = sorted({m for m in self.icon_groups.values()}, key=lambda m: m[0])

        self.build_seconds = time.perf_counter() - started
        self.log(
            f"image index: {len(self.ids)} icons in {self.build_seconds:.2f}s"
            + (f", {len(self.errors)} failed" if self.errors else "")
        )

    def __len__(self):
        return len(self.ids)

    def search(self, im, top_k=8, allowed_ids=None):
        """Rank the gallery against ``im``.

        ``allowed_ids`` restricts the ranking to a subset of monster ids (used
        to match the element first and only then the monster art); rows outside
        the subset get ``-inf`` so they can never win.
        """
        started = time.perf_counter()
        if not self.ids:
            return MatchResult([], False, (), 0.0, 0.0)

        tile, tile_metrics = detect_monster_tile(im)
        query_crops, query_hash, query_crop_hashes = query_fingerprint(im)
        n = len(self.ids)
        k = query_crops.shape[0]

        # Compare every stored crop with every query crop.
        dots = self.flat @ query_crops.T  # (N*5, K)
        colour_scores = dots.reshape(n, len(CROPS), k).max(axis=(1, 2)) / FEATURE_DIM
        hash_scores = (self.phash @ query_hash) / 63.0
        verify_hash_scores = (
            self.phash_crops_flat @ query_crop_hashes.T
        ).reshape(n, len(CROPS), k).max(axis=(1, 2)) / 63.0
        scores = colour_scores + HASH_WEIGHT * hash_scores

        allowed_mask = np.ones(n, dtype=bool)
        if allowed_ids is not None:
            allowed_mask[:] = False
            for mid in allowed_ids:
                row = self.id_to_row.get(mid)
                if row is not None:
                    allowed_mask[row] = True
            if not allowed_mask.any():
                allowed_mask[:] = True
        scores = np.where(allowed_mask, scores, -np.inf)

        order = np.argsort(-scores)
        best_score = float(scores[order[0]])
        best_id = self.ids[int(order[0])]

        # A group of byte-identical icons is equally valid.  Also include any
        # ids whose score is numerically tied with the winner.
        tie_ids = set(self.icon_groups.get(best_id, (best_id,)))
        tie_ids.update(
            self.ids[int(row)]
            for row in np.where(allowed_mask & (scores >= best_score - 1e-6))[0]
        )

        candidates = []
        seen = set()
        for row in order:
            row = int(row)
            if not np.isfinite(scores[row]):
                break
            mid = self.ids[row]
            if mid in seen:
                continue
            if len(candidates) >= top_k and tie_ids.issubset(seen):
                break
            if len(candidates) >= top_k and mid not in tie_ids:
                continue
            seen.add(mid)
            candidates.append(
                Candidate(
                    monster_id=mid,
                    score=float(scores[row]),
                    colour_score=float(colour_scores[row]),
                    hash_score=float(hash_scores[row]),
                    verify_hash_score=float(verify_hash_scores[row]),
                    rank=len(candidates) + 1,
                    same_icon=mid in self.icon_groups.get(best_id, ()),
                )
            )

        # Byte-identical icons are equally valid even if they are outside the
        # normal top-k window.
        for mid in sorted(tie_ids):
            if mid in seen:
                continue
            row = self.id_to_row[mid]
            seen.add(mid)
            candidates.append(
                Candidate(
                    monster_id=mid,
                    score=float(scores[row]),
                    colour_score=float(colour_scores[row]),
                    hash_score=float(hash_scores[row]),
                    verify_hash_score=float(verify_hash_scores[row]),
                    rank=len(candidates) + 1,
                    same_icon=True,
                )
            )

        candidates.sort(key=lambda c: (-c.score, c.monster_id))
        for i, cand in enumerate(candidates):
            candidates[i] = Candidate(
                monster_id=cand.monster_id,
                score=cand.score,
                colour_score=cand.colour_score,
                hash_score=cand.hash_score,
                verify_hash_score=cand.verify_hash_score,
                rank=i + 1,
                same_icon=cand.same_icon,
            )

        top_ids = tuple(c.monster_id for c in candidates if c.monster_id in tie_ids)
        outside = [
            float(scores[row])
            for row in order
            if np.isfinite(scores[row]) and self.ids[int(row)] not in tie_ids
        ]
        margin = best_score - max(outside) if outside else 0.0
        elapsed = (time.perf_counter() - started) * 1000
        return MatchResult(
            candidates=candidates,
            ambiguous=len(top_ids) > 1,
            top_ids=top_ids,
            margin=float(margin),
            elapsed_ms=elapsed,
            tile=tile,
            tile_metrics=tile_metrics,
        )
