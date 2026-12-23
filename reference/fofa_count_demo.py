#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
FOFA 命中数量查询 Demo（对标 quake_count_demo.py · Key-Only，无需 email）

用法示例:
    python fofa_count_demo.py --key <KEY> --domain example.com --count

    # 缺省读环境变量 FOFA_KEY
    python fofa_count_demo.py --domain example.com --count

    # 全量模式（默认只搜一年内数据，--full 搜全部）
    python fofa_count_demo.py --key KEY --domain example.com --count --full

    # 测试/代理：--base 或环境变量 FOFA_BASE_URL 覆盖 API 地址
    python fofa_count_demo.py --key KEY --domain example.com --base http://127.0.0.1:19002

说明:
    - 调用 GET /api/v1/search/all，size=1 只取一条，命中总数在响应 size 字段返回，无需拉取明细。
    - 对应 Quake 的 /api/v3/search/quake_service（meta.pagination.total）。
    - 官方文档 search/all 参数表仅 qbase64/fields/page/size/full/r_type，key 单独即可（email+key 是旧版写法）。
    - error=true 时打印平台错误（如 "[-700] 账号无效"）。
"""
import argparse
import base64
import os
import sys

try:
    import requests
except ImportError:
    sys.exit("[!] 缺少依赖 requests，请先执行: pip install requests")


def api_url(base=None):
    base = base or os.environ.get("FOFA_BASE_URL", "https://fofa.info")
    return base.rstrip("/") + "/api/v1/search/all"


def build_query(domain: str) -> str:
    """把域名拼成 FOFA 查询语句：domain="example.com" """
    domain = domain.strip().strip('"').strip("'")
    return f'domain="{domain}"'


def qbase64(query: str) -> str:
    """查询语句 base64 编码（FOFA API 要求 qbase64 参数）。"""
    return base64.b64encode(query.encode("utf-8")).decode("utf-8")


def fetch_total(key: str, domain: str, full: bool = False, base: str = None) -> int:
    params = {
        "key": key,           # key-only，无需 email
        "qbase64": qbase64(build_query(domain)),
        "size": 1,            # 只取 1 条，命中总数在 size 字段
        "fields": "host,ip,port",
    }
    if full:
        params["full"] = "true"
    resp = requests.get(api_url(base), params=params, timeout=30)
    resp.raise_for_status()
    data = resp.json()

    if data.get("error"):
        msg = data.get("errmsg") or data.get("message") or str(data)
        sys.exit(f"[!] 查询失败：{msg}")
    total = data.get("size")
    if total is None:
        sys.exit("[!] 响应中未找到 size 字段，请确认接口返回结构")
    return int(total)


def main():
    parser = argparse.ArgumentParser(
        description="FOFA 命中数量查询 Demo · Key-Only（实时查询 size 字段）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python fofa_count_demo.py --key KEY --domain example.com --count",
    )
    parser.add_argument("--key", metavar="KEY",
                        help="FOFA API Key（个人中心）；缺省读环境变量 FOFA_KEY")
    parser.add_argument("--domain", required=True,
                        help="要统计的域名，如 example.com")
    parser.add_argument("--count", action="store_true",
                        help="输出该域名的命中数量（本 demo 的核心输出）")
    parser.add_argument("--full", action="store_true",
                        help="搜索全部数据（默认只搜一年内）")
    parser.add_argument("--base", metavar="URL",
                        help="API 基地址（默认 https://fofa.info；测试可用环境变量 FOFA_BASE_URL）")
    args = parser.parse_args()

    key = args.key or os.environ.get("FOFA_KEY")
    if not key:
        parser.error("未提供 API Key：请用 --key 传入，或设置环境变量 FOFA_KEY")

    total = fetch_total(key, args.domain, args.full, args.base)
    print(f'域名 "{args.domain}" 命中资产数量: {total} 条')
    if args.count:
        print(f"count={total}")


if __name__ == "__main__":
    main()
