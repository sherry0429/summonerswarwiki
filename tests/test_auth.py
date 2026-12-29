import sqlite3
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))

from auth import TokenAuth  # noqa: E402


class TokenAuthTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp(prefix="sw-auth-test-"))
        self.db = self.tmp / "auth.db"
        conn = sqlite3.connect(self.db)
        conn.execute(
            """
            CREATE TABLE t_users (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                mac TEXT NOT NULL,
                username TEXT NOT NULL UNIQUE,
                token TEXT NOT NULL UNIQUE,
                created_at TEXT NOT NULL,
                expires_at TEXT NOT NULL
            )
            """
        )
        conn.execute(
            "INSERT INTO t_users (mac, username, token, created_at, expires_at) VALUES (?, ?, ?, ?, ?)",
            ("00:00:00:00:00:00", "admin", "valid-token", "2026-01-01T00:00:00+00:00", "2099-01-01T00:00:00+00:00"),
        )
        conn.execute(
            "INSERT INTO t_users (mac, username, token, created_at, expires_at) VALUES (?, ?, ?, ?, ?)",
            ("00:00:00:00:00:01", "expired", "expired-token", "2020-01-01T00:00:00+00:00", "2020-01-02T00:00:00+00:00"),
        )
        conn.commit()
        conn.close()

    def tearDown(self):
        import shutil
        shutil.rmtree(self.tmp, ignore_errors=True)

    def test_valid_token(self):
        auth = TokenAuth(self.db)
        self.assertEqual(auth.get_admin_token(), "valid-token")
        user = auth.validate("valid-token")
        self.assertIsNotNone(user)
        self.assertEqual(user["username"], "admin")

    def test_invalid_and_expired_tokens(self):
        auth = TokenAuth(self.db)
        self.assertIsNone(auth.validate("missing"))
        self.assertIsNone(auth.validate("expired-token"))


if __name__ == "__main__":
    unittest.main()
