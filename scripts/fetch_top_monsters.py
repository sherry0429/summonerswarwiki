#!/usr/bin/env python3
"""
swlens.io - get_top_monsters_by_stat 请求复现脚本

接口:  GET https://www.swlens.io/api/public/rest/rpc/get_top_monsters_by_stat
参数:  唯一查询参数 __args，值是 JSON 序列化后再做 URL 编码的字符串

解码后的 __args（s39 版本，最新捕获）:
    {
      "p_sort_by":  "pick_count",   # 排序字段
      "p_limit":    1000,           # 返回条数上限
      "p_min_picks": 1,             # 最少被选择次数
      "p_min_level": null,          # 最低等级过滤（null = 不限制）
      "p_period":   "s39"           # 统计周期 / 赛季（s39）
    }

编码后（与原始请求完全一致）:
    __args=%7B%22p_sort_by%22%3A%22pick_count%22%2C%22p_limit%22%3A1000%2C%22p_min_picks%22%3A1%2C%22p_min_level%22%3Anull%2C%22p_period%22%3A%22s39%22%7D

用法:
    python3 scripts/fetch_top_monsters.py                      # s39 默认参数，打印前 10 条 + 保存 JSON
    python3 scripts/fetch_top_monsters.py --period s38 --limit 2000 --min-picks 0
    python3 scripts/fetch_top_monsters.py --sort-by pick_rate
    python3 scripts/fetch_top_monsters.py --cookie 'a=b; c=d'  # 用浏览器里复制的 cookie
    python3 scripts/fetch_top_monsters.py --decode-only        # 只打印参数，不发请求
    python3 scripts/fetch_top_monsters.py --url                # 只打印完整 URL

说明:
    接口前面有 Vercel 机器人防护（403 deny / 429 challenge）。只带 cookie 的
    裸请求仍会拿到 429 "Vercel Security Checkpoint" 页面，必须让浏览器先通过
    验证、生成 x-vercel-challenge-solution（或 _vcrcs 等）再带上来。
    脚本检测到拦截页面时，退出码为 1 并提示。
"""

import argparse
import json
import sys
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
DATA_DIR = ROOT / "bak" if (ROOT / "bak").is_dir() else ROOT

BASE_URL = "https://www.swlens.io"
ENDPOINT = "/api/public/rest/rpc/get_top_monsters_by_stat"

# 最新捕获的请求参数（默认使用这一组）
CAPTURED_ARGS = {
    "p_sort_by": "pick_count",
    "p_limit": 1000,
    "p_min_picks": 1,
    "p_min_level": None,
    "p_period": "s39",
}

# s39 原始请求的查询串（逐字节一致）
CAPTURED_QUERY = (
    "__args=%7B%22p_sort_by%22%3A%22pick_count%22%2C%22p_limit%22%3A1000%2C"
    "%22p_min_picks%22%3A1%2C%22p_min_level%22%3Anull%2C%22p_period%22%3A%22s39%22%7D"
)

# 上一版 s38 请求，保留用于对照
S38_QUERY = (
    "__args=%7B%22p_sort_by%22%3A%22pick_count%22%2C%22p_limit%22%3A2000%2C"
    "%22p_min_picks%22%3A0%2C%22p_min_level%22%3Anull%2C%22p_period%22%3A%22s38%22%7D"
)

# 浏览器抓包里的请求头（不含 cookie，cookie 单独传）
DEFAULT_HEADERS = {
    "accept": "*/*",
    "accept-language": "zh-CN,zh;q=0.9",
    "priority": "u=1, i",
    "referer": "https://www.swlens.io/webapp/rta-lens?page=monster&monster_id=16615",
    "sec-ch-ua": '"Chromium";v="152", "Not?A_Brand";v="24", "Google Chrome";v="152"',
    "sec-ch-ua-mobile": "?0",
    "sec-ch-ua-platform": '"macOS"',
    "sec-fetch-dest": "empty",
    "sec-fetch-mode": "cors",
    "sec-fetch-site": "same-origin",
    "user-agent": (
        "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) "
        "AppleWebKit/537.36 (KHTML, like Gecko) Chrome/152.0.0.0 Safari/537.36"
    ),
}


def build_args(
    sort_by: str = "pick_count",
    limit: int = 1000,
    min_picks: int = 1,
    min_level=None,
    period: str = "s39",
) -> dict:
    """按接口要求组装 __args 字典（键顺序与原请求保持一致）。"""
    return {
        "p_sort_by": sort_by,
        "p_limit": limit,
        "p_min_picks": min_picks,
        "p_min_level": min_level,
        "p_period": period,
    }


def encode_args(args: dict) -> str:
    """JSON 紧凑序列化 + URL 编码，得到 __args 值。"""
    raw = json.dumps(args, separators=(",", ":"), ensure_ascii=False)
    return urllib.parse.urlencode({"__args": raw})


def build_url(args=None):
    """拼完整 URL。args 为 None 时用捕获到的原始查询串。"""
    query = CAPTURED_QUERY if args is None else encode_args(args)
    return f"{BASE_URL}{ENDPOINT}?{query}"


def decode_query(url: str) -> dict:
    """从 URL 中解出 __args 字典。"""
    params = urllib.parse.parse_qs(urllib.parse.urlparse(url).query)
    if "__args" not in params:
        raise ValueError("URL 中没有 __args 参数")
    return json.loads(params["__args"][0])


def request(url, cookie=None, headers=None, timeout=30.0):
    """GET 请求，返回响应文本；遇到非 200 或防护页面抛 RuntimeError。"""
    hdrs = dict(headers or DEFAULT_HEADERS)
    if cookie:
        hdrs["cookie"] = cookie
    req = urllib.request.Request(url, headers=hdrs, method="GET")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        body = e.read().decode("utf-8", "replace")
        if "Vercel Security Checkpoint" in body or e.headers.get("x-vercel-mitigated"):
            raise RuntimeError(
                f"HTTP {e.code}: 被 Vercel 安全防护拦截 "
                f"(x-vercel-mitigated: {e.headers.get('x-vercel-mitigated')})。\n"
                "需要在浏览器中通过验证后，用 DevTools 复制该请求的完整内容"
                "（Copy as cURL，含 x-vercel-challenge-solution / _vcrcs 等），"
                "或直接复制响应体另存为 JSON 文件。"
            ) from None
        raise RuntimeError(f"HTTP {e.code} {e.reason}\n{body[:300]}") from None


def extract_rows(data):
    """兼容多种结构：数组 / {data:[...]} / {result:[...]} / {monsters:[...]} 等。"""
    if isinstance(data, list):
        return data, None
    if isinstance(data, dict):
        for key in ("data", "result", "rows", "monsters", "items"):
            if isinstance(data.get(key), list):
                return data[key], key
    return [], None


def main(argv=None):
    p = argparse.ArgumentParser(description="复现 swlens get_top_monsters_by_stat 请求")
    p.add_argument("--sort-by", default="pick_count", help="排序字段 (默认 pick_count)")
    p.add_argument("--limit", type=int, default=1000, help="返回条数上限 (默认 1000)")
    p.add_argument("--min-picks", type=int, default=1, help="最少选择次数 (默认 1)")
    p.add_argument("--min-level", type=int, default=None, help="最低等级，默认不限制")
    p.add_argument("--period", default="s39", help="统计周期/赛季 (默认 s39)")
    p.add_argument("--cookie", default=None, help="浏览器 cookie 字符串（a=b; c=d）")
    p.add_argument("--out", default=None, help="结果保存路径（默认 bak/top_monsters_<period>.json）")
    p.add_argument("--url", action="store_true", help="只打印完整 URL，不发请求")
    p.add_argument("--decode-only", action="store_true", help="只打印参数，不发请求")
    p.add_argument("--timeout", type=float, default=30.0, help="请求超时秒数")
    args = p.parse_args(argv)

    req_args = build_args(args.sort_by, args.limit, args.min_picks, args.min_level, args.period)
    out_path = args.out or str(DATA_DIR / f"top_monsters_{args.period}.json")

    if args.decode_only:
        print("请求: GET", f"{BASE_URL}{ENDPOINT}")
        print("参数 __args (JSON):")
        print(json.dumps(req_args, indent=2, ensure_ascii=False))
        print("编码后:", encode_args(req_args))
        print("与 s39 原始捕获一致:", encode_args(CAPTURED_ARGS) == CAPTURED_QUERY)
        return 0

    # 默认参数时直接用原始查询串，保证逐字节一致
    url = build_url(None if req_args == CAPTURED_ARGS else req_args)
    print(f"GET {url}", file=sys.stderr)
    if args.url:
        return 0

    try:
        text = request(url, cookie=args.cookie, timeout=args.timeout)
    except RuntimeError as e:
        print(f"请求失败: {e}", file=sys.stderr)
        return 1

    try:
        data = json.loads(text)
    except json.JSONDecodeError:
        print("响应不是 JSON，前 300 字符:", file=sys.stderr)
        print(text[:300], file=sys.stderr)
        return 1

    rows, key = extract_rows(data)
    if key:
        print(f"数据字段 '{key}'，共 {len(rows)} 条", file=sys.stderr)
    elif not rows:
        print(f"未识别出数据列表，响应类型: {type(data).__name__}", file=sys.stderr)

    for row in rows[:10]:
        print(json.dumps(row, ensure_ascii=False)[:300])

    with open(out_path, "w", encoding="utf-8") as f:
        json.dump(data, f, ensure_ascii=False, indent=2)
    print(f"完整响应已保存到: {out_path}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
