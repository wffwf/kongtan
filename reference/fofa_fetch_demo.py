#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
FOFA 近 N 天全量记录查询 Demo（对标 quake_fetch_demo.py，连续翻页 /api/v1/search/next）

用法示例:
    python fofa_fetch_demo.py --key <KEY> --domain example.com --days 7

    # 缺省读环境变量 FOFA_KEY
    python fofa_fetch_demo.py --domain example.com

    # 全量模式（默认只搜一年内数据，--full 搜全部）+ 限制条数
    python fofa_fetch_demo.py --domain example.com --full --limit 200

    # 输出原始 JSON / 提取字段展示（默认，字段与 quake_fetch_demo.py 对齐）
    python fofa_fetch_demo.py --domain example.com --days 7 --json

说明:
    - 对标 Quake 的 /api/v3/scroll/quake_service：使用 FOFA 连续翻页接口 /api/v1/search/next，
      携带响应中的 next id 持续翻页取全，避免页码翻页的数据错位问题。
    - FOFA 无 Quake 式的时间窗参数（start_time/end_time）；时间范围只能通过 --full
      （一年内 vs 全部）粗粒度控制，近 N 天语义由 lastupdatetime 字段在展示侧标注（需专业版）。
    - PAGE_SIZE/MAX_PAGES 常量语义与 quake_fetch_demo.py 一致（对应 scan_policy.page_size/max_pages）。
    - 提取字段与 quake_fetch_demo.py 对齐（11 项：url/host/ip/port/协议/状态码/标题/备案号/主体/国家/省份）。
    - 请求速率建议 <2/s（FOFA 官方建议），脚本内置 0.6s 间隔节流。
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

API_NEXT_URL = "https://fofa.info/api/v1/search/next"
PAGE_SIZE = 100
MAX_PAGES = 500  # 安全上限，防止异常死循环（对应 scan_policy.max_pages 默认值）
REQUEST_INTERVAL = 0.6  # 官方建议 <2 req/s，取 0.6s 间隔留余量


def api_url(base=None):
    """API 地址（FOFA_BASE_URL 环境变量或 --base 可覆盖，默认官方）。"""
    base = base or os.environ.get("FOFA_BASE_URL", "https://fofa.info")
    return base.rstrip("/") + "/api/v1/search/next"

# 11 个关注字段：显示标签 + FOFA fields 名（与 quake_fetch_demo.py 的 FIELD_PATHS 对齐）
FOFA_FIELDS = [
    ("url", "link"),                 # 资产 URL（Quake: url/service.http.url/http_load_url）
    ("host", "host"),                # 主机名（Quake: service.http.host）
    ("ip", "ip"),
    ("port", "port"),
    ("service.name", "protocol"),    # 协议（Quake: service.name）
    ("status_code", "status_code"),  # HTTP 状态码
    ("title", "title"),
    ("licence", "icp"),              # 备案号（Quake: service.http.icp.licence）
    ("unit", None),                  # 备案主体：FOFA 标准字段不含主体名，置空（-）
    ("country_cn", "country_name"),  # 国家（Quake: location.country_cn）
    ("province_cn", "region"),       # 省份（Quake: location.province_cn）
]
FIELD_NAMES = ",".join(f for _, f in FOFA_FIELDS if f) + ",lastupdatetime"
LABELS = {
    "url": "url", "host": "域名", "ip": "ip", "port": "端口",
    "service.name": "协议", "status_code": "状态码", "title": "标题",
    "licence": "备案号", "unit": "主体",
    "country_cn": "国家", "province_cn": "省份",
}


def build_query(domain: str) -> str:
    """把域名拼成 FOFA 查询语句：domain="example.com" """
    domain = domain.strip().strip('"').strip("'")
    return f'domain="{domain}"'


def qbase64(query: str) -> str:
    return base64.b64encode(query.encode("utf-8")).decode("utf-8")


def _val(v):
    """None/空 显示为 '-'，0 等合法值原样显示。"""
    if v is None or v == "":
        return "-"
    return v


def _oneline(v):
    if v is None:
        return "-"
    if isinstance(v, (list, dict)):
        v = json.dumps(v, ensure_ascii=False)
    return str(v).replace("\r", " ").replace("\n", " ").strip()


def print_human(records, field_list=None):
    """人类可读格式展示（对齐 quake_fetch_demo.py 的分块格式）。"""
    if not records:
        print("(无记录)")
        return
    if field_list is None:
        field_list = [f for _, f in FOFA_FIELDS if f] + ["lastupdatetime"]
    width = len(str(len(records)))
    for idx, rec in enumerate(records, 1):
        # results 原始为"按 fields 顺序的二维数组"；若已是 dict（fetch_all 返回值）直接用
        d = rec if isinstance(rec, dict) else dict(zip(field_list, rec))
        print(f"\n[{idx:0{width}d}]")
        for key, fofa_field in FOFA_FIELDS:
            label = LABELS.get(key, key)
            raw = d.get(fofa_field) if fofa_field else None
            if fofa_field == "link" and isinstance(raw, list):
                # link 可能为数组：逐条拆行展示
                vals = raw if raw else ["-"]
                print(f"  {label:<4}: {'; '.join(str(v) for v in vals):<40}")
                continue
            disp = _val(raw)
            print(f"  {label:<4}: {str(disp):<40}")
        lu = d.get("lastupdatetime")
        if lu:
            print(f"  {'更新':<4}: {lu}  （FOFA 最后更新时间；时间过滤需 --full/--days 策略在查询侧控制）")


def fetch_all(key: str, domain: str, limit: int = 0,
              full: bool = False, max_pages: int = MAX_PAGES, base: str = None) -> list:
    """连续翻页取全（对齐 quake_fetch_demo.py::fetch_all 控制流）。"""
    base_params = {
        "key": key,           # key-only，无需 email
        "qbase64": qbase64(build_query(domain)),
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
                params["size"] = max(1, remaining)  # 最后一页按剩余收缩，不多拉

        time.sleep(REQUEST_INTERVAL)  # 官方建议 <2 req/s
        resp = requests.get(api_url(base), params=params, timeout=60)
        resp.raise_for_status()
        data = resp.json()

        if data.get("error"):
            sys.exit(f"[!] 查询失败：{data.get('message') or data}")

        results = data.get("results") or []
        if limit and limit > 0:
            take = limit - len(records)
            results = results[:take] if take > 0 else []
        records.extend(results)
        print(f"[进度] 第 {page} 页，本次 {len(results)} 条，累计 {len(records)} 条", file=sys.stderr)

        # 停止判定：达 limit → 停；results 为空 → 末页；无 next 游标 → 末页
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
            print(f"[警告] 已达最大翻页数 {max_pages}，提前停止（剩余留待下轮）", file=sys.stderr)
            break

    print(f"[完成] 共 {len(records)} 条", file=sys.stderr)
    # results 是"按 fields 顺序的二维数组"，此处转成 dict 列表便于统一处理
    return [dict(zip(field_list, rec)) for rec in records]


def main():
    parser = argparse.ArgumentParser(
        description="FOFA 全量记录查询 Demo（连续翻页 search/next，提取关注字段展示）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python fofa_fetch_demo.py --key KEY --domain example.com --days 7",
    )
    parser.add_argument("--key", metavar="KEY",
                        help="FOFA API Key；缺省读环境变量 FOFA_KEY")
    parser.add_argument("--domain", required=True,
                        help="要查询的域名，如 example.com")
    parser.add_argument("--days", type=int, default=0, metavar="N",
                        help="（语义提示）FOFA API 无时间窗参数；此参数仅作展示标注，"
                             "实际范围由 --full 控制（默认一年内 / --full 全部）")
    parser.add_argument("--full", action="store_true",
                        help="搜索全部数据（默认只搜一年内）")
    parser.add_argument("--limit", type=int, default=0, metavar="N",
                        help="最多拉取 N 条（默认 0=不限）；N>0 时末页按剩余收缩 size")
    parser.add_argument("--max-pages", type=int, default=MAX_PAGES, metavar="N",
                        help=f"最大翻页数（默认 {MAX_PAGES}，防死循环兜底）")
    parser.add_argument("--json", action="store_true",
                        help="输出原始 JSON（不提取字段、不美化）")
    parser.add_argument("--base", metavar="URL",
                        help="API 基地址（默认 https://fofa.info；测试可用环境变量 FOFA_BASE_URL）")
    args = parser.parse_args()

    key = args.key or os.environ.get("FOFA_KEY")
    if not key:
        parser.error("未提供 API Key：请用 --key 传入，或设置环境变量 FOFA_KEY")
    if args.limit < 0:
        parser.error("--limit 必须 >= 0（0 = 不限制）")
    if args.days < 0:
        parser.error("--days 必须 >= 0（仅作展示标注）")

    records = fetch_all(key, args.domain, limit=args.limit,
                        full=args.full, max_pages=args.max_pages, base=args.base)
    if args.json:
        print(json.dumps(records, ensure_ascii=False))
    else:
        if records:
            field_list = [f for _, f in FOFA_FIELDS if f] + ["lastupdatetime"]
            print_human(records, field_list)


if __name__ == "__main__":
    main()
