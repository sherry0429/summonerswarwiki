import base64
import io
import json
import sqlite3
import sys
import threading
import unittest
import urllib.error
import urllib.request
from pathlib import Path

from PIL import Image, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from server import App, AppHTTPServer, Handler  # noqa: E402


def admin_token():
    conn = sqlite3.connect(ROOT / "src" / "db" / "summonerswar.db")
    try:
        row = conn.execute(
            "SELECT token FROM t_users WHERE username = 'admin' ORDER BY id LIMIT 1"
        ).fetchone()
    finally:
        conn.close()
    if not row:
        raise RuntimeError("admin token missing from src/db/summonerswar.db")
    return row[0]


class ApiTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.token = admin_token()
        cls.app = App(ROOT)
        cls.server = AppHTTPServer(("127.0.0.1", 0), Handler, cls.app)
        cls.port = cls.server.server_address[1]
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls) -> None:
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join(timeout=5)

    def url(self, path: str) -> str:
        return f"http://127.0.0.1:{self.port}{path}"

    def request_json(self, path, payload=None, raw=None, content_type=None, token=None):
        headers = {"X-Auth-Token": self.token if token is None else token}
        if payload is not None:
            raw = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        elif content_type:
            headers["Content-Type"] = content_type
        req = urllib.request.Request(self.url(path), data=raw, headers=headers)
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:
                body = resp.read()
                return resp.status, json.loads(body.decode("utf-8")), resp.headers
        except urllib.error.HTTPError as exc:
            body = exc.read()
            return exc.code, json.loads(body.decode("utf-8")), exc.headers

    def test_status(self) -> None:
        status, data, _ = self.request_json("/api/status")
        self.assertEqual(status, 200)
        self.assertGreater(data["monsters"], 1900)
        self.assertGreater(data["icons"], 1900)
        self.assertGreater(data["stats"], 900)
        self.assertGreater(data["tagged"], 1000)

    def test_unauthorized_without_token(self) -> None:
        status, data, _ = self.request_json("/api/status", token="")
        self.assertEqual(status, 401)
        self.assertFalse(data["matched"])

        status, data, _ = self.request_json("/api/status", token="invalid-token")
        self.assertEqual(status, 401)

    def test_monster_list_and_filters(self) -> None:
        status, data, _ = self.request_json("/api/monsters?limit=3")
        self.assertEqual(status, 200)
        self.assertTrue(data["ok"])
        self.assertGreater(data["total"], 1900)
        self.assertEqual(len(data["monsters"]), 3)
        sample = data["monsters"][0]
        self.assertIsNotNone(sample["natural_stars"])
        self.assertGreater(sample["base_hp"], 0)
        self.assertGreater(sample["base_attack"], 0)
        self.assertGreater(sample["base_defense"], 0)
        self.assertGreater(sample["base_speed"], 0)
        self.assertIsNotNone(sample["crit_rate"])
        self.assertTrue(sample["image_url"].startswith("/images/"))

        status, data, _ = self.request_json("/api/monsters?element=water&stars=5&limit=5")
        self.assertEqual(status, 200)
        self.assertTrue(data["ok"])
        self.assertGreater(data["total"], 0)
        self.assertTrue(
            all(
                monster["element"] == "Water" and monster["natural_stars"] == 5
                for monster in data["monsters"]
            )
        )

    def test_monster_list_sort_and_pagination(self) -> None:
        status, data, _ = self.request_json(
            "/api/monsters?sort=hp&order=desc&limit=10&offset=0"
        )
        self.assertEqual(status, 200)
        self.assertEqual(data["sort"], "hp")
        self.assertEqual(data["order"], "desc")
        self.assertEqual(len(data["monsters"]), 10)
        self.assertGreater(data["total"], 1900)
        hp_values = [monster["base_hp"] for monster in data["monsters"]]
        self.assertEqual(hp_values, sorted(hp_values, reverse=True))

        status, page2, _ = self.request_json(
            "/api/monsters?sort=hp&order=desc&limit=10&offset=10"
        )
        self.assertEqual(status, 200)
        self.assertEqual(len(page2["monsters"]), 10)
        self.assertNotEqual(
            [monster["monster_id"] for monster in data["monsters"]],
            [monster["monster_id"] for monster in page2["monsters"]],
        )

        status, asc, _ = self.request_json(
            "/api/monsters?sort=hp&order=asc&limit=3&offset=0"
        )
        self.assertEqual(status, 200)
        asc_values = [monster["base_hp"] for monster in asc["monsters"]]
        self.assertEqual(asc_values, sorted(asc_values))

    def test_monster_tags_and_filter(self) -> None:
        status, data, _ = self.request_json("/api/monsters?limit=10")
        self.assertEqual(status, 200)
        self.assertTrue(data["ok"])
        self.assertTrue(any(monster["tags"] for monster in data["monsters"]))
        for monster in data["monsters"]:
            self.assertIsInstance(monster["tags"], list)

        status, data, _ = self.request_json(
            "/api/monsters?tag=aoe_immunity&limit=10"
        )
        self.assertEqual(status, 200)
        self.assertGreater(data["total"], 0)
        self.assertTrue(
            all(
                any(tag["key"] == "aoe_immunity" for tag in monster["tags"])
                for monster in data["monsters"]
            )
        )

        status, data, _ = self.request_json(
            "/api/monsters?tag=%E7%BE%A4%E4%BD%93%E5%85%8D%E7%96%AB&limit=10"
        )
        self.assertEqual(status, 200)
        self.assertGreater(data["total"], 0)

        status, data, _ = self.request_json(
            "/api/monsters?tag=defense_break&limit=10"
        )
        self.assertEqual(status, 200)
        self.assertGreater(data["total"], 0)
        self.assertTrue(
            all(
                any(tag["key"] == "defense_break" for tag in monster["tags"])
                for monster in data["monsters"]
            )
        )

        status, data, _ = self.request_json(
            "/api/monsters?tag=oblivion&limit=10"
        )
        self.assertEqual(status, 200)
        self.assertGreater(data["total"], 0)
        self.assertTrue(
            all(
                any(tag["key"] == "oblivion" for tag in monster["tags"])
                for monster in data["monsters"]
            )
        )

        status, data, _ = self.request_json(
            "/api/monsters?q=%E7%BE%A4%E4%BD%93%E5%85%8D%E7%96%AB&limit=10"
        )
        self.assertEqual(status, 200)
        self.assertGreater(data["total"], 0)

    def test_name_search(self) -> None:
        status, data, _ = self.request_json("/api/search?name=Bastet")
        self.assertEqual(status, 200)
        self.assertTrue(data["matched"])
        monster = data["monsters"][0]
        self.assertEqual(monster["name"], "Bastet")
        self.assertIsNotNone(monster["pick_rate"])
        self.assertGreater(monster["base_hp"], 0)
        self.assertGreater(monster["base_attack"], 0)
        self.assertGreater(monster["base_defense"], 0)
        self.assertGreater(monster["base_speed"], 0)
        self.assertIsNotNone(monster["crit_rate"])
        self.assertTrue(monster["tags"])
        self.assertTrue(monster["image"]["url"].startswith("/images/"))

    def test_name_search_family(self) -> None:
        status, data, _ = self.request_json("/api/search?name=Desert%20Queen")
        self.assertEqual(status, 200)
        self.assertTrue(data["matched"])
        families = [m["family_name"] for m in data["monsters"]]
        self.assertIn("Desert Queen", families)
        self.assertGreaterEqual(len(families), 5)

    def test_id_search(self) -> None:
        status, data, _ = self.request_json("/api/search?monster_id=20511")
        self.assertEqual(status, 200)
        self.assertTrue(data["matched"])
        monster = data["monsters"][0]
        self.assertEqual(monster["monster_id"], 20511)
        self.assertTrue(monster["nightmare_picks"])
        self.assertEqual(len(monster["nightmare_picks"]), 3)
        self.assertGreater(monster["nightmare_total"], 3)
        self.assertEqual(monster["nightmare_returned"], 3)
        first = monster["nightmare_picks"][0]
        self.assertTrue(first["opponent1"]["name"])
        self.assertTrue(first["opponent2"]["name"])
        self.assertTrue(first["opponent1"]["image_url"].startswith("/images/"))
        self.assertGreater(first["pick_total"], 0)

    def test_nightmare_limit_all(self) -> None:
        status, data, _ = self.request_json(
            "/api/search?monster_id=20511&embed_images=none&nightmare_limit=0"
        )
        self.assertEqual(status, 200)
        self.assertEqual(len(data["monster"]["nightmare_picks"]), 20)
        self.assertEqual(data["monster"]["nightmare_returned"], 20)
        self.assertEqual(data["monster"]["nightmare_total"], 20)

    def test_image_search(self) -> None:
        with Image.open(ROOT / "bak" / "images" / "20505.png") as raw:
            query = raw.convert("RGB").resize((48, 48), Image.LANCZOS).filter(
                ImageFilter.GaussianBlur(1.2)
            )
        buf = io.BytesIO()
        query.save(buf, "PNG")
        b64 = base64.b64encode(buf.getvalue()).decode("ascii")
        status, data, _ = self.request_json(
            "/api/search", {"image_base64": f"data:image/png;base64,{b64}", "embed_images": "none"}
        )
        self.assertEqual(status, 200)
        self.assertTrue(data["matched"])
        self.assertEqual(data["match_type"], "image")
        self.assertEqual(data["monsters"][0]["monster_id"], 20505)
        self.assertGreaterEqual(data["confidence"], 90)
        self.assertGreater(len(data["candidates"]), 1)
        self.assertIsNone(data["monsters"][0]["image"]["base64"])
        self.assertEqual(
            data["nightmare_picks"], data["monsters"][0]["nightmare_picks"]
        )
        self.assertEqual(
            data["nightmare_available"], data["monsters"][0]["nightmare_available"]
        )
        self.assertEqual(data["nightmare_limit"], 3)
        self.assertLessEqual(len(data["nightmare_picks"]), 3)

    def test_image_search_raw_post(self) -> None:
        raw = (ROOT / "bak" / "images" / "20511.png").read_bytes()
        status, data, _ = self.request_json(
            "/api/search", raw=raw, content_type="image/png"
        )
        self.assertEqual(status, 200)
        self.assertTrue(data["matched"])
        self.assertEqual(data["monsters"][0]["monster_id"], 20511)

    def test_non_monster_image_rejected(self) -> None:
        from PIL import ImageDraw

        im = Image.new("RGB", (400, 200), "white")
        ImageDraw.Draw(im).text((20, 80), "not a monster icon", fill="black")
        im = im.resize((100, 100), Image.LANCZOS)
        buf = io.BytesIO()
        im.save(buf, "PNG")
        b64 = base64.b64encode(buf.getvalue()).decode("ascii")
        status, data, _ = self.request_json(
            "/api/search", {"image_base64": b64, "embed_images": "none"}
        )
        self.assertEqual(status, 200)
        self.assertFalse(data["matched"])
        self.assertFalse(data["verified"])
        self.assertTrue(any("结构校验" in note for note in data["notes"]))

    def test_duplicate_icon_notes(self) -> None:
        b64 = base64.b64encode((ROOT / "bak" / "images" / "1000102.png").read_bytes()).decode("ascii")
        status, data, _ = self.request_json("/api/search", {"image_base64": b64, "embed_images": "none"})
        self.assertEqual(status, 200)
        self.assertTrue(data["matched"])
        self.assertTrue(any(c["same_icon"] for c in data["candidates"]))
        self.assertTrue(any("相同图标" in note for note in data["notes"]))

    def test_default_response_embeds_all_images(self) -> None:
        status, data, _ = self.request_json("/api/search?monster_id=20511")
        self.assertEqual(status, 200)
        monster = data["monsters"][0]
        self.assertTrue(monster["image"]["base64"].startswith("data:image/png;base64,"))
        self.assertTrue(monster["image_base64"].startswith("data:image/png;base64,"))
        self.assertTrue(data["image_base64"].startswith("data:image/png;base64,"))
        self.assertTrue(
            monster["nightmare_picks"][0]["opponent1"]["image"]["base64"].startswith(
                "data:image/png;base64,"
            )
        )
        self.assertTrue(
            monster["nightmare_picks"][0]["opponent2"]["image_base64"].startswith(
                "data:image/png;base64,"
            )
        )

    def test_embed_primary(self) -> None:
        status, data, _ = self.request_json("/api/search?monster_id=20511&embed_images=primary")
        self.assertEqual(status, 200)
        image = data["monsters"][0]["image"]
        self.assertTrue(image["base64"].startswith("data:image/png;base64,"))

    def test_missing_image_placeholder(self) -> None:
        with urllib.request.urlopen(self.url("/static/placeholder.svg"), timeout=20) as resp:
            self.assertEqual(resp.status, 200)
            self.assertIn(b"<svg", resp.read())
        with urllib.request.urlopen(self.url("/images/99999999.png"), timeout=20) as resp:
            self.assertEqual(resp.status, 200)
            self.assertEqual(resp.headers.get("X-Placeholder"), "1")
            self.assertIn(b"<svg", resp.read())

    def test_invalid_base64(self) -> None:
        status, data, _ = self.request_json("/api/search", {"image_base64": "!!!not-base64!!!"})
        self.assertEqual(status, 400)
        self.assertFalse(data["matched"])
        self.assertIn("error", data)

    def test_no_match(self) -> None:
        status, data, _ = self.request_json("/api/search?name=ThisMonsterDoesNotExist12345")
        self.assertEqual(status, 200)
        self.assertFalse(data["matched"])
        self.assertEqual(data["monsters"], [])


if __name__ == "__main__":
    unittest.main()
