#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
Quake 命中数量查询 Demo（方式1：实时查询 meta.pagination.total）

用法示例:
    python quake_count_demo.py --api <API_KEY> --domain example.com --count

    # 也可不传 --api，从环境变量读取（QUAKE_API_TOKEN 或 X_QUAKE_TOKEN）
    python quake_count_demo.py --domain example.com --count

说明:
    - 调用 /api/v3/search/quake_service，size=1 只取一页，命中数量在
      meta.pagination.total 中返回，无需拉取明细。
    - code != 0 时打印平台错误信息（如 q3007 积分不足 / q3015 语法错误）。
"""
import argparse
import os
import sys

try:
    import requests
except ImportError:
    sys.exit("[!] 缺少依赖 requests，请先执行: pip install requests")

API_URL = "https://quake.360.net/api/v3/search/quake_service"


def build_query(domain: str) -> str:
    """把域名拼成 Quake 查询语句：domain: "example.com" """
    domain = domain.strip().strip('"').strip("'")
    return f'domain: "{domain}"'


def fetch_total(token: str, domain: str) -> int:
    headers = {
        "X-QuakeToken": token,
        "Content-Type": "application/json",
    }
    payload = {
        "query": build_query(domain),
        "start": 0,
        "size": 1,  # 只取 1 页，命中总数在 meta 里
    }
    resp = requests.post(API_URL, headers=headers, json=payload, timeout=30)
    resp.raise_for_status()
    data = resp.json()

    code = data.get("code", -1)
    if code != 0:
        msg = data.get("message", "未知错误")
        sys.exit(f"[!] 查询失败：{msg} (code={code})")

    total = data.get("meta", {}).get("pagination", {}).get("total")
    if total is None:
        sys.exit("[!] 响应中未找到 meta.pagination.total，请确认接口返回结构")
    return int(total)


def main():
    parser = argparse.ArgumentParser(
        description="Quake 命中数量查询 Demo（实时查询 meta.pagination.total）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python quake_count_demo.py --api KEY --domain example.com --count",
    )
    parser.add_argument(
        "--api", metavar="KEY",
        help="Quake API Key（X-QuakeToken）；缺省读环境变量 QUAKE_API_TOKEN / X_QUAKE_TOKEN",
    )
    parser.add_argument(
        "--domain", required=True,
        help="要统计的域名，如 example.com",
    )
    parser.add_argument(
        "--count", action="store_true",
        help="输出该域名的命中数量（本 demo 的核心输出）",
    )
    args = parser.parse_args()

    token = args.api or os.environ.get("QUAKE_API_TOKEN") or os.environ.get("X_QUAKE_TOKEN")
    if not token:
        parser.error(
            "未提供 API Key：请用 --api 传入，或设置环境变量 QUAKE_API_TOKEN / X_QUAKE_TOKEN"
        )

    total = fetch_total(token, args.domain)
    print(f'域名 "{args.domain}" 命中资产数量: {total} 条')
    if args.count:
        print(f"count={total}")


if __name__ == "__main__":
    main()
