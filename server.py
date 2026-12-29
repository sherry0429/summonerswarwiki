#!/usr/bin/env python3
"""Summoners War monster lookup server.

Run with ``./run.sh`` (or ``python3 server.py``) and open http://127.0.0.1:7799/.

The HTTP API supports name, monster id and base64 image search; the web UI uses
the same endpoints.  See README.md for the response schema and curl examples.
"""

import argparse
import base64
import binascii
import gzip
import html as html_module
import io
import json
import mimetypes
import os
import sys
import time
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from socketserver import ThreadingMixIn
from typing import Any, Dict, Optional, Tuple
from urllib.parse import parse_qs, unquote, urlparse

from PIL import Image

from auth import TokenAuth
from data_store import PLACEHOLDER_SVG, ROOT, log
from sqlite_store import SQLiteStore

MAX_BODY = 32 * 1024 * 1024
MAX_IMAGE_PIXELS = 40_000_000
Image.MAX_IMAGE_PIXELS = MAX_IMAGE_PIXELS

WEB_DIR = ROOT / "src" / "web"


def normalize_base_path(value):
    """Normalise a reverse-proxy sub-path, e.g. "swapii/" -> "/swapii"."""
    value = (value or "").strip()
    if not value:
        return ""
    if not value.startswith("/"):
        value = "/" + value
    return value.rstrip("/") or ""


# ---------------------------------------------------------------------------
# Image input decoding
# ---------------------------------------------------------------------------


class BadImage(ValueError):
    pass


def image_from_bytes(raw: bytes) -> Image.Image:
    if not raw:
        raise BadImage("empty image data")
    if len(raw) > MAX_BODY:
        raise BadImage("image is too large (max 32 MB)")
    try:
        im = Image.open(io.BytesIO(raw))
        if im.width * im.height > MAX_IMAGE_PIXELS:
            raise BadImage("image dimensions are too large")
        im.load()
        # Copy the first frame so the file handle can be released.
        return im.copy()
    except BadImage:
        raise
    except Exception as exc:
        raise BadImage(f"cannot decode image: {exc}") from exc


def image_from_base64(value: str) -> Image.Image:
    text = "".join(str(value).split())
    if not text:
        raise BadImage("empty image_base64")
    if text.startswith("data:"):
        header, sep, payload = text.partition(",")
        if not sep:
            raise BadImage("malformed data URL")
        if "base64" not in header.lower():
            raise BadImage("data URL must be base64-encoded")
        text = payload
    text = text.replace("-", "+").replace("_", "/")
    text += "=" * (-len(text) % 4)
    try:
        raw = base64.b64decode(text, validate=False)
    except (binascii.Error, ValueError) as exc:
        raise BadImage(f"invalid base64: {exc}") from exc
    return image_from_bytes(raw)


# ---------------------------------------------------------------------------
# Application / search logic
# ---------------------------------------------------------------------------


class App:
    def __init__(self, root: Path = ROOT, base_path="", db_path=None) -> None:
        self.root = Path(root)
        self.base_path = normalize_base_path(base_path)
        self.db_path = Path(db_path) if db_path else self.root / "src" / "db" / "summonerswar.db"
        self.auth = TokenAuth(self.db_path)
        self.store = SQLiteStore(
            self.root,
            db_path=self.db_path,
            log_fn=log,
            url_prefix=self.base_path,
        )
        self.started = time.time()
        self.admin_token = self.auth.get_admin_token()
        log(f"admin token: {self.admin_token}")

    def search(
        self,
        image_base64=None,
        raw_image=None,
        monster_id=None,
        name=None,
        embed="all",
        top_k=8,
        nightmare_limit=3,
    ):
        started = time.perf_counter()
        with self.store.lock:
            self.store.ensure_fresh()
            store = self.store

            if image_base64 or raw_image:
                try:
                    im = image_from_base64(image_base64) if image_base64 else image_from_bytes(raw_image or b"")
                except BadImage as exc:
                    return HTTPStatus.BAD_REQUEST, {
                        "matched": False,
                        "error": str(exc),
                        "query": {"type": "image"},
                    }
                result = store.search_card(im, top_k=max(1, min(top_k, 20)))
                candidates = sorted(
                    result.candidates,
                    key=lambda c: (-c.score, store.pick_sort_key(c.monster_id)),
                )
                if not candidates:
                    return HTTPStatus.OK, {
                        "matched": False,
                        "match_type": "image",
                        "error": "没有可用的图标索引",
                        "query": {"type": "image"},
                        "monsters": [],
                        "candidates": [],
                        "notes": ["没有可用的图标索引；请确认 images/ 目录中存在图标文件"],
                    }

                # Among byte-identical icons choose the most-picked one as the
                # primary record; all equal names remain available as candidates.
                top_group = [c for c in candidates if c.same_icon]
                primary = (top_group or candidates)[0]
                primary_id = primary.monster_id
                best = candidates[0]
                matched = result.verified and bool(store.metas.get(primary_id, {}).get("name"))

                candidate_list = []
                for cand in candidates:
                    item = store.summary(cand.monster_id, embed=(embed == "all"))
                    item.update(
                        {
                            "score": round(cand.score, 6),
                            "colour_score": round(cand.colour_score, 6),
                            "hash_score": round(cand.hash_score, 6),
                            "verify_hash_score": round(cand.verify_hash_score, 6),
                            "rank": cand.rank,
                            "same_icon": cand.same_icon,
                        }
                    )
                    candidate_list.append(item)

                for rank, item in enumerate(candidate_list, 1):
                    item["rank"] = rank

                notes = []
                if result.ambiguous:
                    names = [store.summary(mid)["display_name"] for mid in result.top_ids]
                    notes.append(f"{len(names)} 个魔灵使用相同图标：{'、'.join(names)}")
                if not result.verified:
                    notes.append("未通过图标结构校验，可能不是目标魔灵图标；以下仅为相似度最高的候选")
                elif not matched:
                    notes.append("匹配到候选，但缺少魔灵名称元数据")

                primary_record = store.build_record(
                    primary_id, embed=embed, nightmare_limit=nightmare_limit
                )
                payload = {
                    "matched": matched,
                    "match_type": "image",
                    "monster": primary_record,
                    "image_url": primary_record["image_url"],
                    "image_base64": primary_record.get("image_base64"),
                    # Convenience aliases: image queries often consume the
                    # top-level response directly.  They mirror the primary
                    # monster record (monster.nightmare_picks also exists).
                    "nightmare_picks": primary_record["nightmare_picks"],
                    "nightmare_available": primary_record["nightmare_available"],
                    "nightmare_total": primary_record["nightmare_total"],
                    "nightmare_returned": primary_record["nightmare_returned"],
                    "nightmare_limit": nightmare_limit,
                    "confidence": round(min(99.9, max(0.0, best.colour_score * 100)), 1),
                    "score": round(best.score, 6),
                    "verify_hash_score": round(best.verify_hash_score, 6),
                    "verified": bool(result.verified),
                    "margin": round(result.margin, 6),
                    "query": {
                        "type": "image",
                        "width": im.width,
                        "height": im.height,
                        "bytes": len(raw_image) if raw_image else None,
                    },
                    "monsters": [primary_record],
                    "candidates": candidate_list,
                    "suggestions": [],
                    "notes": notes,
                }
                payload["query"].pop("bytes", None)
                payload["elapsed_ms"] = round((time.perf_counter() - started) * 1000, 2)
                payload["index"] = store.status()
                return HTTPStatus.OK, payload

            if monster_id is not None and str(monster_id).strip():
                try:
                    mid = int(str(monster_id).strip().lstrip("#"))
                except ValueError:
                    return HTTPStatus.BAD_REQUEST, {
                        "matched": False,
                        "error": "monster_id 必须是整数",
                        "query": {"type": "id", "value": str(monster_id)},
                    }
                if mid not in store.metas:
                    return HTTPStatus.OK, {
                        "matched": False,
                        "match_type": "id",
                        "monster": None,
                        "image_url": None,
                        "image_base64": None,
                        "query": {"type": "id", "value": mid},
                        "monsters": [],
                        "candidates": [],
                        "suggestions": [],
                        "notes": [f"未找到 monster_id={mid}"],
                        "elapsed_ms": round((time.perf_counter() - started) * 1000, 2),
                    }
                return HTTPStatus.OK, self._id_payload(mid, embed, started, nightmare_limit)

            if name is not None and str(name).strip():
                matches, suggestions = store.search_name(str(name))
                if matches:
                    records = [
                        store.build_record(mid, embed=embed, nightmare_limit=nightmare_limit)
                        for mid in matches
                    ]
                    return HTTPStatus.OK, {
                        "matched": True,
                        "match_type": "name",
                        "monster": records[0],
                        "image_url": records[0]["image_url"],
                        "image_base64": records[0].get("image_base64"),
                        "confidence": None,
                        "score": None,
                        "margin": None,
                        "query": {"type": "name", "value": str(name).strip()},
                        "monsters": records,
                        "candidates": [store.summary(mid, embed=(embed == "all")) for mid in matches],
                        "suggestions": [],
                        "notes": [],
                        "elapsed_ms": round((time.perf_counter() - started) * 1000, 2),
                        "index": store.status(),
                    }
                return HTTPStatus.OK, {
                    "matched": False,
                    "match_type": "name",
                    "monster": None,
                    "image_url": None,
                    "image_base64": None,
                    "query": {"type": "name", "value": str(name).strip()},
                    "monsters": [],
                    "candidates": [store.summary(mid, embed=(embed == "all")) for mid in suggestions],
                    "suggestions": [store.summary(mid, embed=(embed == "all")) for mid in suggestions],
                    "notes": ["未找到完全匹配的魔灵"] + (
                        ["以下为名称相近的建议"] if suggestions else []
                    ),
                    "elapsed_ms": round((time.perf_counter() - started) * 1000, 2),
                    "index": store.status(),
                }

            return HTTPStatus.BAD_REQUEST, {
                "matched": False,
                "error": "请提供 name、monster_id 或 image_base64 之一",
            }

    def _id_payload(self, mid: int, embed: str, started: float, nightmare_limit=3) -> dict:
        store = self.store
        record = store.build_record(mid, embed=embed, nightmare_limit=nightmare_limit)
        return {
            "matched": True,
            "match_type": "id",
            "monster": record,
            "image_url": record["image_url"],
            "image_base64": record.get("image_base64"),
            "nightmare_picks": record["nightmare_picks"],
            "nightmare_available": record["nightmare_available"],
            "nightmare_total": record["nightmare_total"],
            "nightmare_returned": record["nightmare_returned"],
            "nightmare_limit": nightmare_limit,
            "confidence": None,
            "score": None,
            "margin": None,
            "query": {"type": "id", "value": mid},
            "monsters": [record],
            "candidates": [store.summary(mid, embed=(embed == "all"))],
            "suggestions": [],
            "notes": [],
            "elapsed_ms": round((time.perf_counter() - started) * 1000, 2),
            "index": store.status(),
        }


# ---------------------------------------------------------------------------
# HTTP handler
# ---------------------------------------------------------------------------


def parse_bool_embed(value):
    if value is None:
        return "all"
    v = value.strip().lower()
    if v in ("all", "1", "true", "yes", "on"):
        return "all"
    if v in ("none", "0", "false", "no", "off"):
        return "none"
    return "primary"


def parse_top_k(value, default=8):
    try:
        return max(1, min(20, int(str(value))))
    except (TypeError, ValueError):
        return default


def parse_csv_values(value):
    """Parse a comma-separated query parameter into a clean list."""
    if value is None:
        return []
    return [part.strip() for part in str(value).split(",") if part.strip()]


def parse_list_limit(value, default=None):
    """0 / all means no limit; otherwise clamp to 1..5000."""
    if value is None or str(value).strip() == "":
        return default
    text = str(value).strip().lower()
    if text in ("all", "0", "none"):
        return None
    try:
        number = int(text)
    except (TypeError, ValueError):
        return default
    return max(1, min(5000, number))


def parse_offset(value, default=0):
    try:
        return max(0, int(str(value)))
    except (TypeError, ValueError):
        return default


def parse_nightmare_limit(value, default=3):
    """0 / all = return every duo; otherwise clamp to 1..100."""
    if value is None or str(value).strip() == "":
        return default
    text = str(value).strip().lower()
    if text in ("all", "0", "none"):
        return 0
    try:
        number = int(text)
    except (TypeError, ValueError):
        return default
    if number < 1:
        return 0
    return min(number, 100)


class Handler(BaseHTTPRequestHandler):
    server_version = "SWMonsterLookup/1.0"
    protocol_version = "HTTP/1.1"

    @property
    def app(self) -> App:
        return self.server.app  # type: ignore[attr-defined]

    # -- auth -----------------------------------------------------------

    def _request_token(self):
        token = self.headers.get("X-Auth-Token")
        if token:
            return token.strip()
        authorization = self.headers.get("Authorization") or ""
        if authorization.lower().startswith("bearer "):
            return authorization[7:].strip()
        return ""

    def _require_auth(self):
        token = self._request_token()
        user = self.app.auth.validate(token)
        if not user:
            self._error(HTTPStatus.UNAUTHORIZED, "unauthorized")
            return None
        return user

    # -- output helpers -------------------------------------------------

    def _send(
        self,
        status,
        body,
        content_type,
        extra_headers=None,
        cache="no-store",
        compress=True,
    ):
        headers = {
            "Content-Type": content_type,
            "Cache-Control": cache,
            "Access-Control-Allow-Origin": "*",
            "X-Content-Type-Options": "nosniff",
        }
        if extra_headers:
            headers.update(extra_headers)
        if (
            compress
            and len(body) >= 1024
            and "gzip" in (self.headers.get("Accept-Encoding") or "").lower()
        ):
            body = gzip.compress(body, compresslevel=6)
            headers["Content-Encoding"] = "gzip"
            headers["Vary"] = "Accept-Encoding"
        headers["Content-Length"] = str(len(body))
        self.send_response(status)
        for key, value in headers.items():
            self.send_header(key, value)
        self.end_headers()
        if self.command != "HEAD":
            try:
                self.wfile.write(body)
            except (BrokenPipeError, ConnectionResetError):
                pass

    def _json(self, status: int, payload: dict) -> None:
        body = json.dumps(payload, ensure_ascii=False, separators=(",", ":"), allow_nan=False).encode(
            "utf-8"
        )
        self._send(status, body, "application/json; charset=utf-8")

    def _error(self, status: int, message: str) -> None:
        self._json(status, {"matched": False, "error": message})

    def _serve_file(self, path, cache, content_type=None):
        try:
            st = path.stat()
            data = path.read_bytes()
        except OSError:
            self._error(HTTPStatus.NOT_FOUND, "file not found")
            return
        etag = f'W/"{st.st_mtime_ns:x}-{st.st_size:x}"'
        if self.headers.get("If-None-Match") == etag:
            self.send_response(HTTPStatus.NOT_MODIFIED)
            self.send_header("ETag", etag)
            self.send_header("Cache-Control", cache)
            self.send_header("Access-Control-Allow-Origin", "*")
            self.end_headers()
            return
        ctype = content_type or mimetypes.guess_type(path.name)[0] or "application/octet-stream"
        self._send(
            HTTPStatus.OK,
            data,
            ctype,
            extra_headers={"ETag": etag},
            cache=cache,
            compress=ctype.startswith(("text/", "application/javascript", "application/json", "image/svg")),
        )

    def _serve_html(self, path, cache="no-cache"):
        try:
            text = path.read_text(encoding="utf-8")
        except OSError:
            self._error(HTTPStatus.NOT_FOUND, "file not found")
            return
        token = self.app.auth.get_admin_token() or ""
        text = text.replace("__ADMIN_TOKEN__", html_module.escape(token))
        self._send(
            HTTPStatus.OK,
            text.encode("utf-8"),
            "text/html; charset=utf-8",
            cache=cache,
            compress=True,
        )

    # -- routes ---------------------------------------------------------

    def _redirect(self, location):
        self.send_response(HTTPStatus.MOVED_PERMANENTLY)
        self.send_header("Location", location)
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Content-Length", "0")
        self.end_headers()

    def _route_path(self, parsed):
        """Strip the configured reverse-proxy prefix from a request path."""
        path = unquote(parsed.path)
        base = self.app.base_path
        if not base:
            return path
        if path == base:
            suffix = ("?" + parsed.query) if parsed.query else ""
            self._redirect(base + "/" + suffix)
            return None
        if path.startswith(base + "/"):
            return path[len(base):]
        return path

    def do_OPTIONS(self) -> None:
        self.send_response(HTTPStatus.NO_CONTENT)
        self.send_header("Access-Control-Allow-Origin", "*")
        self.send_header("Access-Control-Allow-Methods", "GET, POST, HEAD, OPTIONS")
        self.send_header("Access-Control-Allow-Headers", "Content-Type, X-Auth-Token, Authorization")
        self.send_header("Content-Length", "0")
        self.end_headers()

    def do_HEAD(self) -> None:
        self.do_GET(head_only=True)

    def do_GET(self, head_only: bool = False) -> None:
        parsed = urlparse(self.path)
        path = self._route_path(parsed)
        if path is None:
            return
        if path == "/":
            self._serve_html(WEB_DIR / "index.html", cache="no-cache")
            return
        if path in ("/list", "/list.html"):
            self._serve_html(WEB_DIR / "list.html", cache="no-cache")
            return
        if path == "/list/":
            self._redirect((self.app.base_path or "") + "/list")
            return
        if path.startswith("/static/"):
            rel = path[len("/static/") :]
            target = (WEB_DIR / rel).resolve()
            try:
                target.relative_to(WEB_DIR.resolve())
            except ValueError:
                self._error(HTTPStatus.NOT_FOUND, "not found")
                return
            self._serve_file(target, cache="no-cache")
            return
        if path.startswith("/images/"):
            self._serve_image(path[len("/images/") :])
            return
        if path.startswith("/api/"):
            if self._require_auth() is None:
                return
        if path == "/api/monsters":
            params = parse_qs(parsed.query, keep_blank_values=True)
            elements = []
            for key in ("element", "elements", "el"):
                elements.extend(parse_csv_values(params.get(key, [None])[0]))
            stars = []
            for key in ("stars", "star", "natural_stars"):
                stars.extend(parse_csv_values(params.get(key, [None])[0]))
            tags = []
            for key in ("tag", "tags"):
                tags.extend(parse_csv_values(params.get(key, [None])[0]))
            query = params.get(
                "q", params.get("name", params.get("query", [None]))
            )[0]
            sort = params.get("sort", ["stars"])[0]
            order = params.get("order", ["desc"])[0]
            order = "asc" if str(order).strip().lower() == "asc" else "desc"
            limit = parse_list_limit(params.get("limit", [None])[0])
            offset = parse_offset(params.get("offset", [0])[0])
            try:
                with self.app.store.lock:
                    self.app.store.ensure_fresh()
                    total, records = self.app.store.list_monsters(
                        elements=elements,
                        stars=stars,
                        tags=tags,
                        query=query,
                        sort=sort,
                        order=order,
                        limit=limit,
                        offset=offset,
                    )
            except Exception as exc:
                log(f"list error: {type(exc).__name__}: {exc}")
                self._error(HTTPStatus.INTERNAL_SERVER_ERROR, f"服务器内部错误: {exc}")
                return
            self._json(
                HTTPStatus.OK,
                {
                    "ok": True,
                    "total": total,
                    "count": len(records),
                    "offset": offset,
                    "limit": limit,
                    "sort": sort,
                    "order": order,
                    "filters": {
                        "elements": elements,
                        "stars": stars,
                        "tags": tags,
                        "query": query,
                    },
                    "monsters": records,
                    "index": self.app.store.status(),
                },
            )
            return
        if path == "/api/search":
            params = parse_qs(parsed.query, keep_blank_values=True)
            image_b64 = params.get("image_base64", params.get("image", params.get("base64", [None])))[0]
            if image_b64:
                # Unencoded '+' in a query string is decoded to a space by
                # parse_qs; base64 uses '+', so restore it.
                image_b64 = image_b64.replace(" ", "+")
            monster_id = params.get("monster_id", params.get("id", [None]))[0]
            name = params.get("name", params.get("q", params.get("query", params.get("monster_name", [None]))))[0]
            embed = parse_bool_embed(params.get("embed_images", [None])[0])
            top_k = parse_top_k(params.get("top_k", [None])[0])
            nightmare_limit = parse_nightmare_limit(
                params.get("nightmare_limit", params.get("nightmare_top", [None]))[0]
            )
            try:
                status, payload = self.app.search(
                    image_base64=image_b64,
                    monster_id=monster_id,
                    name=name,
                    embed=embed,
                    top_k=top_k,
                    nightmare_limit=nightmare_limit,
                )
            except Exception as exc:
                log(f"search error: {type(exc).__name__}: {exc}")
                self._error(HTTPStatus.INTERNAL_SERVER_ERROR, f"服务器内部错误: {exc}")
                return
            self._json(status, payload)
            return
        if path == "/api/status":
            self._json(HTTPStatus.OK, {"ok": True, **self.app.store.status()})
            return
        if path == "/favicon.ico":
            self._serve_file(WEB_DIR / "placeholder.svg", cache="max-age=3600")
            return
        self._error(HTTPStatus.NOT_FOUND, "not found")

    def _serve_image(self, filename: str) -> None:
        filename = unquote(filename)
        if "/" in filename or "\\" in filename:
            self._error(HTTPStatus.NOT_FOUND, "not found")
            return
        stem, suffix = os.path.splitext(filename)
        if not stem.isdigit() or suffix.lower() not in (".png", ".webp", ".jpg", ".jpeg"):
            self._error(HTTPStatus.NOT_FOUND, "not found")
            return
        target = (self.app.store.images_root / filename).resolve()
        try:
            target.relative_to(self.app.store.images_root.resolve())
        except ValueError:
            self._error(HTTPStatus.NOT_FOUND, "not found")
            return
        if target.is_file():
            self._serve_file(target, cache="no-cache")
            return
        # Missing icon: serve the placeholder instead of a broken image.
        self._send(
            HTTPStatus.OK,
            PLACEHOLDER_SVG,
            "image/svg+xml",
            extra_headers={"X-Placeholder": "1"},
            cache="no-store",
            compress=False,
        )

    def do_POST(self) -> None:
        parsed = urlparse(self.path)
        path = self._route_path(parsed)
        if path is None:
            return
        if path.startswith("/api/"):
            if self._require_auth() is None:
                return
        if path == "/api/reload":
            self._read_body()  # consume request body
            try:
                self.app.store.rebuild()
            except Exception as exc:
                log(f"reload error: {type(exc).__name__}: {exc}")
                self._error(HTTPStatus.INTERNAL_SERVER_ERROR, f"重建索引失败: {exc}")
                return
            self._json(HTTPStatus.OK, {"ok": True, **self.app.store.status()})
            return
        if path != "/api/search":
            self._error(HTTPStatus.NOT_FOUND, "not found")
            return

        raw = self._read_body()
        if raw is None:
            return
        content_type = (self.headers.get("Content-Type") or "").split(";")[0].strip().lower()
        image_b64 = None
        monster_id = None
        name = None
        embed = "all"
        top_k = 8
        nightmare_limit = 3

        if content_type.startswith("image/") or content_type in (
            "application/octet-stream",
            "binary/octet-stream",
        ):
            params = parse_qs(parsed.query, keep_blank_values=True)
            embed = parse_bool_embed(params.get("embed_images", [None])[0])
            top_k = parse_top_k(params.get("top_k", [None])[0])
            nightmare_limit = parse_nightmare_limit(
                params.get("nightmare_limit", params.get("nightmare_top", [None]))[0]
            )
            status, payload = self.app.search(
                raw_image=raw, embed=embed, top_k=top_k, nightmare_limit=nightmare_limit
            )
            self._json(status, payload)
            return

        try:
            text = raw.decode("utf-8")
        except UnicodeDecodeError:
            status, payload = self.app.search(raw_image=raw, embed=embed, top_k=top_k)
            self._json(status, payload)
            return

        if content_type == "application/x-www-form-urlencoded":
            form = parse_qs(text, keep_blank_values=True)
            image_b64 = form.get("image_base64", form.get("image", form.get("base64", [None])))[0]
            if image_b64:
                image_b64 = image_b64.replace(" ", "+")
            monster_id = form.get("monster_id", form.get("id", [None]))[0]
            name = form.get("name", form.get("q", form.get("query", form.get("monster_name", [None]))))[0]
            embed = parse_bool_embed(form.get("embed_images", [None])[0])
            top_k = parse_top_k(form.get("top_k", [None])[0])
            nightmare_limit = parse_nightmare_limit(
                form.get("nightmare_limit", form.get("nightmare_top", [None]))[0]
            )
        else:
            try:
                data = json.loads(text) if text.strip() else {}
            except json.JSONDecodeError as exc:
                self._error(HTTPStatus.BAD_REQUEST, f"invalid JSON: {exc}")
                return
            if not isinstance(data, dict):
                self._error(HTTPStatus.BAD_REQUEST, "JSON body must be an object")
                return
            image_b64 = data.get("image_base64") or data.get("image") or data.get("base64")
            monster_id = data.get("monster_id", data.get("id"))
            name = data.get("name", data.get("q", data.get("query", data.get("monster_name"))))
            embed = parse_bool_embed(str(data.get("embed_images")) if data.get("embed_images") is not None else None)
            top_k = parse_top_k(str(data.get("top_k")) if data.get("top_k") is not None else None)
            nightmare_limit = parse_nightmare_limit(
                data.get("nightmare_limit", data.get("nightmare_top"))
            )

        try:
            status, payload = self.app.search(
                image_base64=image_b64,
                monster_id=monster_id,
                name=name,
                embed=embed,
                top_k=top_k,
                nightmare_limit=nightmare_limit,
            )
        except Exception as exc:
            log(f"search error: {type(exc).__name__}: {exc}")
            self._error(HTTPStatus.INTERNAL_SERVER_ERROR, f"服务器内部错误: {exc}")
            return
        self._json(status, payload)

    def _read_body(self):
        try:
            length = int(self.headers.get("Content-Length") or "0")
        except ValueError:
            self._error(HTTPStatus.BAD_REQUEST, "invalid Content-Length")
            return None
        if length <= 0:
            return b""
        if length > MAX_BODY:
            self._error(HTTPStatus.REQUEST_ENTITY_TOO_LARGE, "request body is too large")
            return None
        data = self.rfile.read(length)
        if len(data) != length:
            self._error(HTTPStatus.BAD_REQUEST, "incomplete request body")
            return None
        return data

    def log_message(self, fmt: str, *args) -> None:
        # Keep the console readable: log API calls and errors, not every asset.
        path = urlparse(self.path).path
        if path.startswith("/api/") or self.command in ("POST", "PUT"):
            log(f"{self.address_string()} {self.command} {path} → {args[1] if len(args) > 1 else ''}")


class ThreadingHTTPServer(ThreadingMixIn, HTTPServer):
    """Threaded HTTP server compatible with Python 3.6."""
    daemon_threads = True
    allow_reuse_address = True


class AppHTTPServer(ThreadingHTTPServer):
    def __init__(self, addr, handler, app):
        self.app = app
        super(AppHTTPServer, self).__init__(addr, handler)


def main(argv=None):
    parser = argparse.ArgumentParser(description="Summoners War monster lookup server")
    parser.add_argument("--host", default="127.0.0.1", help="bind address (default: 127.0.0.1)")
    parser.add_argument("--port", type=int, default=7799, help="port (default: 7799; 0 = random)")
    parser.add_argument("--root", default=str(ROOT), help="data directory")
    parser.add_argument(
        "--db",
        default=os.environ.get("SW_DB_PATH", ""),
        help="SQLite database path (default: <root>/src/db/summonerswar.db)",
    )
    parser.add_argument(
        "--base-path",
        default=os.environ.get("SW_BASE_PATH", ""),
        help="reverse-proxy sub-path, e.g. /swapii (default: SW_BASE_PATH or empty)",
    )
    args = parser.parse_args(argv)

    root = Path(args.root).resolve()
    db_path = Path(args.db).resolve() if args.db else None
    app = App(root, base_path=args.base_path, db_path=db_path)
    server = AppHTTPServer((args.host, args.port), Handler, app)
    host, port = server.server_address[:2]
    shown_host = "127.0.0.1" if host in ("0.0.0.0", "::") else host
    base = app.base_path or ""
    print(f"\n  Summoners War monster lookup → http://{shown_host}:{port}{base}/\n", flush=True)
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\nshutting down…", flush=True)
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
