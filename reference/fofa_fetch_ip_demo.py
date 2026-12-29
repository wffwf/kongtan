#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
FOFA 近 N 天全量记录查询 Demo（按 IP 查询，连续翻页 /api/v1/search/next 取全）

对标: quake_fetch_ip_demo.py（ip: "<IP>" 查询）
用法示例:
    python fofa_fetch_ip_demo.py --email <EMAIL> --key <KEY> --ip 1.2.3.4 --full

    # 也可不传 --email/--key，从环境变量读取（FOFA_EMAIL / FOFA_KEY）
    # 支持 IPv4 / IPv6 / CIDR 段（如 1.2.3.0/24，FOFA 语法 ip="1.2.3.0/24"）

说明:
    - 调用 /api/v1/search/next 连续翻页，避免页码翻页的数据错位。
    - 查询语句 = ip="<传入值>"（FOFA 语法；CIDR 直接支持）。
    - FOFA 无时间窗参数：范围由 --full 控制（默认一年内 / --full 全部），--days 仅作展示标注。
    - 默认只提取关注字段并以人类可读格式展示；加 --json 输出原始完整 JSON。
    - 请求速率建议 <2/s，脚本内置 0.6s 间隔节流。
"""
import argparse
import base64
import json
import os
import sys
import time

try:
    import requests
except ImportError:
    sys.exit("[!] 缺少依赖 requests，请先执行: pip install requests")

PAGE_SIZE = 100
MAX_PAGES = 500  # 安全上限（对应 scan_policy.max_pages 默认值）
REQUEST_INTERVAL = 0.6  # 官方建议 <2 req/s


def api_url(base=None):
    base = base or os.environ.get("FOFA_BASE_URL", "https://fofa.info")
    return base.rstrip("/") + "/api/v1/search/next"


# 11 个关注字段（与 quake_fetch_ip_demo.py 的 FIELD_PATHS 对齐；FOFA 无备案主体，unit 恒空）
FOFA_FIELDS = [
    ("url", "link"),
    ("host", "host"),
    ("ip", "ip"),
    ("port", "port"),
    ("service.name", "protocol"),
    ("status_code", "status_code"),
    ("title", "title"),
    ("licence", "icp"),
    ("unit", None),
    ("country_cn", "country_name"),
    ("province_cn", "region"),
]
FIELD_NAMES = ",".join(f for _, f in FOFA_FIELDS if f) + ",lastupdatetime"
LABELS = {
    "url": "url", "host": "域名", "ip": "ip", "port": "端口",
    "service.name": "协议", "status_code": "状态码", "title": "标题",
    "licence": "备案号", "unit": "主体",
    "country_cn": "国家", "province_cn": "省份",
}


def build_query(ip: str) -> str:
    """把 IP/CIDR 拼成 FOFA 查询语句：ip="1.2.3.4" / ip="1.2.3.0/24" / ip="2409::1" """
    ip = ip.strip().strip('"').strip("'")
    return f'ip="{ip}"'


def qbase64(query: str) -> str:
    return base64.b64encode(query.encode("utf-8")).decode("utf-8")


def _val(v):
    if v is None or v == "":
        return "-"
    return v


def print_human(records):
    """人类可读展示（对齐 quake_fetch_ip_demo.py 分块格式）。"""
    if not records:
        print("(无记录)")
        return
    width = len(str(len(records)))
    for idx, rec in enumerate(records, 1):
        print(f"\n[{idx:0{width}d}]")
        for key, fofa_field in FOFA_FIELDS:
            label = LABELS.get(key, key)
            raw = rec.get(fofa_field) if fofa_field else None
            if fofa_field == "link" and isinstance(raw, list):
                vals = raw if raw else ["-"]
                print(f"  {label:<4}: {'; '.join(str(v) for v in vals):<40}")
                continue
            print(f"  {label:<4}: {str(_val(raw)):<40}")
        lu = rec.get("lastupdatetime")
        if lu:
            print(f"  {'更新':<4}: {lu}  （FOFA 最后更新时间）")


def fetch_all(key, ip, limit=0, full=False, max_pages=MAX_PAGES):
    """连续翻页取全（控制流与域名版 fetch_all 一致）。"""
    base_params = {
        "key": key,
        "qbase64": qbase64(build_query(ip)),
        "fields": FIELD_NAMES,
        "size": PAGE_SIZE,
    }
    if full:
        base_params["full"] = "true"

    field_list = [f for _, f in FOFA_FIELDS if f] + ["lastupdatetime"]
    records = []
    next_id = None

    for page in range(1, max_pages + 1):
        params = dict(base_params)
        if next_id:
            params["next"] = next_id
        if limit and limit > 0:
            remaining = limit - len(records)
            if remaining < base_params["size"]:
                params["size"] = max(1, remaining)

        time.sleep(REQUEST_INTERVAL)
        resp = requests.get(api_url(), params=params, timeout=60)
        resp.raise_for_status()
        data = resp.json()

        if data.get("error"):
            sys.exit(f"[!] 查询失败：{data.get('errmsg') or data.get('message') or data}")

        results = data.get("results") or []
        if limit and limit > 0:
            take = limit - len(records)
            results = results[:take] if take > 0 else []
        records.extend(results)
        print(f"[进度] 第 {page} 页，本次 {len(results)} 条，累计 {len(records)} 条", file=sys.stderr)

        if limit and limit > 0 and len(records) >= limit:
            break
        if not results:
            print("[完成] 已到最后一页（results 为空）", file=sys.stderr)
            break
        next_id = data.get("next")
        if not next_id:
            print("[完成] 已到最后一页（无 next 游标）", file=sys.stderr)
            break
        if page >= max_pages:
            print(f"[警告] 已达最大翻页数 {max_pages}，提前停止", file=sys.stderr)
            break

    print(f"[完成] 共 {len(records)} 条", file=sys.stderr)
    return [dict(zip(field_list, rec)) for rec in records]


def main():
    parser = argparse.ArgumentParser(
        description="FOFA 按 IP 查询 Demo（连续翻页 search/next）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python fofa_fetch_ip_demo.py --email a@b.com --key KEY --ip 1.2.3.4 --full",
    )
    parser.add_argument("--email", metavar="EMAIL",
                        help="FOFA 账号邮箱；缺省读环境变量 FOFA_EMAIL（仅兼容旧习惯，非必需）")
    parser.add_argument("--key", metavar="KEY",
                        help="FOFA API Key；缺省读环境变量 FOFA_KEY")
    parser.add_argument("--ip", required=True, metavar="IP",
                        help="要查询的 IP / IPv6 / CIDR 段（如 1.2.3.4、2409::1、1.2.3.0/24）")
    parser.add_argument("--days", type=int, default=0, metavar="N",
                        help="（语义提示）FOFA 无时间窗参数；实际范围由 --full 控制")
    parser.add_argument("--full", action="store_true",
                        help="搜索全部数据（默认只搜一年内）")
    parser.add_argument("--limit", type=int, default=0, metavar="N",
                        help="最多拉取 N 条（默认 0=不限）")
    parser.add_argument("--max-pages", type=int, default=MAX_PAGES, metavar="N",
                        help=f"最大翻页数（默认 {MAX_PAGES}）")
    parser.add_argument("--json", action="store_true",
                        help="输出原始 JSON")
    parser.add_argument("--base", metavar="URL",
                        help="API 基地址（测试可用环境变量 FOFA_BASE_URL）")
    args = parser.parse_args()

    key = args.key or os.environ.get("FOFA_KEY")
    if not key:
        parser.error("未提供 API Key：请用 --key 传入，或设置环境变量 FOFA_KEY")
    if args.limit < 0:
        parser.error("--limit 必须 >= 0")

    records = fetch_all(key, args.ip, limit=args.limit, full=args.full,
                        max_pages=args.max_pages)
    if args.json:
        print(json.dumps(records, ensure_ascii=False))
    else:
        print_human(records)


if __name__ == "__main__":
    main()
