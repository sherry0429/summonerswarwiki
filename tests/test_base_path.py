import http.client
import json
import sqlite3
import sys
import threading
import unittest
import urllib.error
import urllib.request
from pathlib import Path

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
    return row[0]


class BasePathTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.token = admin_token()
        cls.app = App(ROOT, base_path="/swapii")
        cls.server = AppHTTPServer(("127.0.0.1", 0), Handler, cls.app)
        cls.port = cls.server.server_address[1]
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()
        cls.thread.join(timeout=5)

    def url(self, path):
        return "http://127.0.0.1:{}{}".format(self.port, path)

    def auth_headers(self):
        return {"X-Auth-Token": self.token}

    def test_prefixed_status_and_unprefixed_status(self):
        for path in ("/swapii/api/status", "/api/status"):
            request = urllib.request.Request(self.url(path), headers=self.auth_headers())
            with urllib.request.urlopen(request, timeout=20) as resp:
                data = json.loads(resp.read().decode("utf-8"))
            self.assertTrue(data["ok"])
            self.assertGreater(data["icons"], 1900)

    def test_prefixed_search_urls(self):
        request = urllib.request.Request(
            self.url("/swapii/api/search?monster_id=20511&embed_images=none"),
            headers=self.auth_headers(),
        )
        with urllib.request.urlopen(request, timeout=20) as resp:
            data = json.loads(resp.read().decode("utf-8"))
        self.assertTrue(data["matched"])
        self.assertEqual(data["monster"]["image_url"], "/swapii/images/20511.png")
        self.assertEqual(data["monster"]["image"]["url"], "/swapii/images/20511.png")

    def test_prefixed_assets(self):
        with urllib.request.urlopen(self.url("/swapii/images/20511.png"), timeout=20) as resp:
            self.assertEqual(resp.status, 200)
            self.assertEqual(resp.headers.get("Content-Type"), "image/png")
            self.assertGreater(len(resp.read()), 1000)

        with urllib.request.urlopen(self.url("/swapii/static/style.css"), timeout=20) as resp:
            self.assertEqual(resp.status, 200)
            self.assertIn(b"--gold", resp.read())

        with urllib.request.urlopen(self.url("/swapii/"), timeout=20) as resp:
            html = resp.read().decode("utf-8")
        self.assertIn('href="static/style.css"', html)
        self.assertIn('src="static/app.js"', html)
        self.assertIn('href="list"', html)
        self.assertIn('name="sw-token"', html)
        self.assertNotIn('__ADMIN_TOKEN__', html)
        self.assertNotIn('href="/static/style.css"', html)

    def test_prefixed_list_page(self):
        with urllib.request.urlopen(self.url("/swapii/list"), timeout=20) as resp:
            self.assertEqual(resp.status, 200)
            html = resp.read().decode("utf-8")
        self.assertIn('href="static/list.css"', html)
        self.assertIn('src="static/list.js"', html)
        self.assertIn('href="./"', html)
        self.assertIn('name="sw-token"', html)
        self.assertNotIn('__ADMIN_TOKEN__', html)

        with urllib.request.urlopen(self.url("/swapii/static/list.js"), timeout=20) as resp:
            self.assertEqual(resp.status, 200)
            self.assertIn(b"api/monsters", resp.read())

        with urllib.request.urlopen(self.url("/swapii/static/list.css"), timeout=20) as resp:
            self.assertEqual(resp.status, 200)
            self.assertIn(b".list-table", resp.read())

        request = urllib.request.Request(
            self.url("/swapii/api/monsters?sort=speed&order=desc&limit=10"),
            headers=self.auth_headers(),
        )
        with urllib.request.urlopen(request, timeout=20) as resp:
            data = json.loads(resp.read().decode("utf-8"))
        self.assertTrue(data["ok"])
        self.assertEqual(data["sort"], "speed")
        self.assertEqual(data["order"], "desc")
        self.assertEqual(len(data["monsters"]), 10)

        request = urllib.request.Request(
            self.url("/swapii/api/monsters?tag=aoe_immunity&limit=5"),
            headers=self.auth_headers(),
        )
        with urllib.request.urlopen(request, timeout=20) as resp:
            data = json.loads(resp.read().decode("utf-8"))
        self.assertTrue(data["ok"])
        self.assertGreater(data["total"], 0)
        self.assertTrue(
            all(any(tag["key"] == "aoe_immunity" for tag in monster["tags"]) for monster in data["monsters"])
        )

    def test_list_trailing_slash_redirect(self):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=20)
        conn.request("GET", "/swapii/list/")
        resp = conn.getresponse()
        self.assertEqual(resp.status, 301)
        self.assertEqual(resp.getheader("Location"), "/swapii/list")
        resp.read()
        conn.close()

    def test_prefix_redirect(self):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=20)
        conn.request("GET", "/swapii")
        resp = conn.getresponse()
        self.assertEqual(resp.status, 301)
        self.assertEqual(resp.getheader("Location"), "/swapii/")
        resp.read()
        conn.close()

    def test_unknown_prefixed_path_is_404(self):
        try:
            urllib.request.urlopen(self.url("/swapii/nope"), timeout=20)
        except urllib.error.HTTPError as exc:
            self.assertEqual(exc.code, 404)
            data = json.loads(exc.read().decode("utf-8"))
            self.assertFalse(data["matched"])
        else:
            self.fail("expected HTTP 404")


if __name__ == "__main__":
    unittest.main()
