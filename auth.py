"""Token authentication backed by the t_users table in SQLite."""

import sqlite3
from datetime import datetime, timezone
from pathlib import Path


def parse_timestamp(value):
    text = str(value or "").strip()
    if not text:
        return None
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    try:
        parsed = datetime.fromisoformat(text)
    except ValueError:
        return None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


class TokenAuth:
    def __init__(self, db_path):
        self.db_path = Path(db_path)

    def _connect(self):
        return sqlite3.connect(f"file:{self.db_path.as_posix()}?mode=ro", uri=True)

    def get_admin_token(self):
        conn = self._connect()
        try:
            row = conn.execute(
                "SELECT token FROM t_users WHERE username = 'admin' ORDER BY id LIMIT 1"
            ).fetchone()
        finally:
            conn.close()
        return row[0] if row else None

    def validate(self, token):
        if not token:
            return None
        conn = self._connect()
        try:
            row = conn.execute(
                """
                SELECT id, mac, username, token, created_at, expires_at
                FROM t_users
                WHERE token = ?
                LIMIT 1
                """,
                (str(token).strip(),),
            ).fetchone()
        finally:
            conn.close()
        if not row:
            return None
        expires = parse_timestamp(row[5])
        if expires is None or expires <= datetime.now(timezone.utc):
            return None
        return {
            "id": row[0],
            "mac": row[1],
            "username": row[2],
            "token": row[3],
            "created_at": row[4],
            "expires_at": row[5],
        }
