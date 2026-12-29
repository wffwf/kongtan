#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
Quake 近 N 天全量记录查询 Demo（按 IP 查询，深度查询 /scroll 翻页取全）

用法示例:
    python quake_fetch_ip_demo.py --api <API_KEY> --ip 1.2.3.4 --days 7

    # 也可不传 --api，从环境变量读取（QUAKE_API_TOKEN 或 X_QUAKE_TOKEN）
    # 支持 IPv4 / IPv6 / CIDR 段（如 1.2.3.0/24）

说明:
    - 调用 /api/v3/scroll/quake_service，时间窗 = [now - N天, now]（UTC），
      循环携带 pagination_id 翻页，直到取完全部记录。
    - 查询语句 = ip: "<传入值>"。
    - 默认只提取关注字段并以人类可读格式展示；加 --json 输出原始完整 JSON。
    - 进度信息输出到 stderr。
"""
import argparse
import datetime
import json
import os
import sys

try:
    import requests
except ImportError:
    sys.exit("[!] 缺少依赖 requests，请先执行: pip install requests")

API_URL = "https://quake.360.net/api/v3/scroll/quake_service"
PAGE_SIZE = 100
MAX_PAGES = 500  # 安全上限，防止异常死循环（对应 scan_policy.max_pages 默认值）

# 10 个关注字段：显示标签 + 对应 Quake 原始 JSON 路径（按序取第一个存在的值）
FIELD_PATHS = [
    ("url",         ("url", "service.http.url", "service.http.http_load_url")),
    ("host",        ("service.http.host",)),
    ("ip",          ("ip",)),
    ("port",        ("port",)),
    ("service.name", ("service.name",)),
    ("status_code", ("service.http.status_code",)),
    ("title",       ("service.http.title",)),
    ("licence",     ("service.http.icp.licence",)),
    ("unit",        ("service.http.icp.main_licence.unit",)),
    ("country_cn",  ("location.country_cn",)),
    ("province_cn", ("location.province_cn",)),
]
LABELS = {
    "url": "url", "host": "域名", "ip": "ip", "port": "端口",
    "service.name": "协议", "status_code": "状态码", "title": "标题",
    "licence": "备案号", "unit": "主体",
    "country_cn": "国家", "province_cn": "省份",
}


def deep_get(record, path, default=None):
    """按点分路径逐层取值（如 service.http.host）；缺失或非 dict 返回 default。"""
    node = record
    for key in path.split("."):
        if not isinstance(node, dict):
            return default
        node = node.get(key)
        if node is None:
            return default
    return node


def _raw_of(record, paths):
    """按路径列表取第一个非空的原始值（未做回退，供人工甄别）。"""
    for p in paths:
        v = deep_get(record, p)
        if v is not None:
            return v
    return None


def extract_fields(record):
    """按 FIELD_PATHS 提取关注字段的原始值（保留原值，不做任何回退）。"""
    return {name: _raw_of(record, paths) for name, paths in FIELD_PATHS}


def _assemble_url(rec):
    """url 缺失时的兜底拼接，scheme 由 service.name 决定：
    - 'http/ssl'（或 'https'）→ https
    - 'http'                → http
    - 其他取值              → 保留原始内容直接拼接（作为 scheme 前缀）
    最后拼 ://host + port。返回 (url, 来源字段 dict)，缺失 host 时返回 (None, None)。
    """
    svc = deep_get(rec, "service") or {}
    http = svc.get("http") if isinstance(svc, dict) else {}
    name = svc.get("name") if isinstance(svc, dict) else None
    host = (http.get("host") if isinstance(http, dict) else None) \
        or deep_get(rec, "domain") \
        or deep_get(rec, "hostname") \
        or deep_get(rec, "ip")
    port = deep_get(rec, "port")
    if not host:
        return None, None

    if name in ("http/ssl", "https"):
        scheme = "https"
    elif name == "http":
        scheme = "http"
    elif isinstance(name, str) and name:
        scheme = name  # 其他取值：保留原始内容直接拼接
    else:
        scheme = "unknown"  # service.name 缺失，无法判断 scheme，显式标注

    url = f"{scheme}://{host}"
    if port:
        url += f":{port}"
    src = {"来源": "拼装", "service.name": name, "scheme": scheme, "host": host, "port": port}
    return url, src


def build_entries(records):
    """把记录展开为展示条目，每条 = (原始记录, 展示 url, url 原始值)。

    url 优先级：url → service.http.url → service.http.http_load_url（list，多值拆分）；
    都缺时按 service.name 兜底拼接（http/ssl→https、http→http、其他原样当 scheme）。
    """
    entries = []
    for rec in records:
        top = deep_get(rec, "url")
        sub = deep_get(rec, "service.http.url")
        loads = deep_get(rec, "service.http.http_load_url")

        if isinstance(loads, list) and loads:
            vals = [u for u in loads if isinstance(u, str) and u]
            if vals:  # 多值/单值均按元素拆分；原始值列展示整个 list 便于甄别
                for u in vals:
                    entries.append((rec, u, loads))
                continue
        if isinstance(top, str) and top:
            entries.append((rec, top, top))
            continue
        if isinstance(sub, str) and sub:
            entries.append((rec, sub, sub))
            continue
        # 都缺 → 按 service.name 兜底拼装，来源字段作为“原始 JSON 关键内容”展示
        url, src = _assemble_url(rec)
        entries.append((rec, url, src))
    return entries


def _val(v):
    """None 显示为 '-'，0 等合法值原样显示。"""
    return "-" if v is None else v


def _oneline(v):
    """把值转成单行字符串（换行等无效字符压成空格），供“原始JSON”列展示。"""
    if v is None:
        return "-"
    return str(v).replace("\r", " ").replace("\n", " ").strip()


def extract_link_urls(rec):
    """从 service.http.link 提取 URL（仅结构化字段，且仅提取 http/https 开头）。

    常规：link = {"img":[{"url","is_inner","md5"}], "other":[...], "iframe":[...], "script":[...]}。
    特殊兜底：兼容 link 为 list / item 为字符串 / 任意层级含 'url' 键 / 未知类别键。
    约束：url 必须以 http:// 或 https:// 开头（过滤 data:/javascript:/mailto: 等），按 url 去重保序。
    返回 [{"cat","url","is_inner","md5"}]。
    """
    link = deep_get(rec, "service.http.link")
    results, seen = [], set()

    def push(cat, item):
        u = item.get("url") if isinstance(item, dict) else item
        if not isinstance(u, str):
            return
        if not u.lower().startswith(("http://", "https://")):  # 仅提取 http/https
            return
        if u in seen:
            return
        seen.add(u)
        results.append({
            "cat": cat,
            "url": u,
            "is_inner": item.get("is_inner") if isinstance(item, dict) else None,
            "md5": item.get("md5") if isinstance(item, dict) else None,
        })

    def walk(node, cat="?"):
        if isinstance(node, dict):
            if "url" in node:  # 元素对象/扁平对象：直接提取 url
                push(cat, node)
            for k, v in node.items():
                if k == "url":
                    continue
                if isinstance(v, (dict, list)):
                    walk(v, k)  # 以子键名作为类别（img/other/iframe/script 或其它特殊键）
        elif isinstance(node, list):
            for it in node:
                walk(it, cat)
        elif isinstance(node, str):
            push(cat, node)  # item 直接就是 url 字符串

    walk(link)
    return results


def print_human(records, show_link=False):
    """人类可读格式分块展示；url 多值（http_load_url）逐条拆分，每个字段显示原始 JSON 值。"""
    if not records:
        print("(无记录)")
        return
    entries = build_entries(records)
    width = len(str(len(entries)))
    seen_rec = set()
    for idx, (rec, url, url_src) in enumerate(entries, 1):
        f = extract_fields(rec)
        print(f"\n[{idx:0{width}d}]")
        for name, _paths in FIELD_PATHS:
            label = LABELS.get(name, name)
            if name == "url":
                disp = _val(url)
                raw = json.dumps(url_src, ensure_ascii=False) if isinstance(url_src, (list, dict)) else url_src
                print(f"  {label:<4}: {disp:<40} 原始: {_oneline(raw)}")
            else:
                raw = f[name]
                if name == "title" and isinstance(raw, str):
                    disp = raw.strip() or "-"  # 首尾去掉无效空白，美观展示
                else:
                    disp = _val(raw)
                print(f"  {label:<4}: {disp:<40} 原始: {_oneline(raw)}")

        if show_link and id(rec) not in seen_rec:  # 同一记录被拆出多条时只展示一次 link
            seen_rec.add(id(rec))
            links = extract_link_urls(rec)
            if links:
                print(f"  link 资源（{len(links)} 条）:")
                for lk in links:
                    inner = "站内" if lk["is_inner"] is True else ("站外" if lk["is_inner"] is False else "-")
                    md5_s = f"  md5={lk['md5']}" if lk.get("md5") else ""
                    print(f"    [{lk['cat']}] {_oneline(lk['url'])}  {inner}{md5_s}")


def build_query(ip: str) -> str:
    """把 IP 拼成 Quake 查询语句：ip: "1.2.3.4"  /  ip: "1.2.3.0/24" /  ip: "2409::1" """
    ip = ip.strip().strip('"').strip("'")
    return f'ip: "{ip}"'


def fetch_all(token: str, ip: str, days: int, limit: int = 10,
              proxy: str = None, insecure: bool = False, cacert: str = None) -> list:
    headers = {
        "X-QuakeToken": token,
        "Content-Type": "application/json",
    }
    proxies = {"http": proxy, "https": proxy} if proxy else None

    # 证书校验：指定 --cacert 用代理 CA 证书；--insecure 跳过校验；否则默认校验证书
    if cacert:
        verify = cacert
    elif insecure:
        verify = False
    else:
        verify = True

    now = datetime.datetime.now(datetime.timezone.utc)
    end = now.strftime("%Y-%m-%d %H:%M:%S")
    start = (now - datetime.timedelta(days=days)).strftime("%Y-%m-%d %H:%M:%S")

    # 注意：除 pagination_id 外的其他查询参数不能更改，翻页时保持 base 不变
    # size 按 limit 收缩，测试期避免多拉浪费积分；limit<=0 视为不限
    page_size = min(PAGE_SIZE, limit) if limit and limit > 0 else PAGE_SIZE
    base = {
        "query": build_query(ip),
        "size": page_size,
        "start_time": start,
        "end_time": end,
    }

    records: list = []
    pagination_id = None

    for page in range(1, MAX_PAGES + 1):
        body = dict(base)
        if pagination_id:
            body["pagination_id"] = pagination_id
        # 最后一页按剩余需求收缩 size，不多拉
        if limit and limit > 0:
            remaining = limit - len(records)
            if remaining < body.get("size", PAGE_SIZE):
                body["size"] = remaining

        resp = requests.post(API_URL, headers=headers, json=body, timeout=60, proxies=proxies, verify=verify)
        resp.raise_for_status()
        data_json = resp.json()

        code = data_json.get("code", -1)
        if code != 0:
            sys.exit(f"[!] 查询失败：{data_json.get('message')} (code={code})")

        data = data_json.get("data") or []
        if limit and limit > 0:
            take = limit - len(records)
            if take <= 0:
                break
            data = data[:take]
        records.extend(data)
        print(f"[进度] 第 {page} 页，本次 {len(data)} 条，累计 {len(records)} 条", file=sys.stderr)

        if limit and limit > 0 and len(records) >= limit:
            break

        # 末页判定（对齐官方文档）：pagination_id 不变 且 data 为空 即最后一页；
        # 实际以 data 为空为界，游标仅用于请求下一页
        if not data:
            print("[完成] 已到最后一页（data 为空）", file=sys.stderr)
            break

        # 取下一页游标
        meta = data_json.get("meta") or {}
        pagination_id = meta.get("pagination_id")

        # 页数达到安全上限（兜底，防死循环）
        if page >= MAX_PAGES:
            print(f"[警告] 已达最大翻页数 {MAX_PAGES}，提前停止", file=sys.stderr)
            break

    print(f"[完成] 共 {len(records)} 条（{start} ~ {end} UTC）", file=sys.stderr)
    return records


def main():
    parser = argparse.ArgumentParser(
        description="Quake 近 N 天全量记录查询 Demo（按 IP，scroll 翻页，提取关注字段展示）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python quake_fetch_ip_demo.py --api KEY --ip 1.2.3.4 --days 7",
    )
    parser.add_argument(
        "--api", metavar="KEY",
        help="Quake API Key（X-QuakeToken）；缺省读环境变量 QUAKE_API_TOKEN / X_QUAKE_TOKEN",
    )
    parser.add_argument(
        "--ip", required=True, metavar="IP",
        help="要查询的 IP（支持 IPv4 / IPv6 / CIDR 段，如 1.2.3.4 或 1.2.3.0/24）",
    )
    parser.add_argument(
        "--days", type=int, required=True, metavar="N",
        help="查询最近 N 天的记录（时间窗 = now - N天 ~ now，UTC）",
    )
    parser.add_argument(
        "--limit", type=int, default=PAGE_SIZE, metavar="N",
        help=f"最多拉取 N 条（默认 {PAGE_SIZE}，即单页大小）；N=0 表示不限制",
    )
    parser.add_argument(
        "--proxy", metavar="URL",
        help="HTTP(S) 代理，如 http://127.0.0.1:8080",
    )
    parser.add_argument(
        "--insecure", action="store_true",
        help="跳过 SSL 证书校验（本地 mitm 类代理自签名证书时使用）",
    )
    parser.add_argument(
        "--cacert", metavar="PATH",
        help="指定 CA 证书文件（代理自签名证书时用此路径校验，替代 --insecure）",
    )
    parser.add_argument(
        "--json", action="store_true",
        help="输出原始完整 JSON（不提取字段、不美化）；默认输出人类可读格式",
    )
    parser.add_argument(
        "--link", action="store_true",
        help="额外展示记录中 service.http.link 提取的 URL 资源（结构化字段，含 img/other/iframe/script）",
    )
    args = parser.parse_args()

    if args.days < 1:
        parser.error("--days 必须 >= 1")

    token = args.api or os.environ.get("QUAKE_API_TOKEN") or os.environ.get("X_QUAKE_TOKEN")
    if not token:
        parser.error(
            "未提供 API Key：请用 --api 传入，或设置环境变量 QUAKE_API_TOKEN / X_QUAKE_TOKEN"
        )

    if args.proxy:
        print(f"[代理] {args.proxy}", file=sys.stderr)
    if args.insecure:
        print("[警告] --insecure 已跳过 SSL 证书校验，仅用于本机代理调试", file=sys.stderr)
    if args.cacert:
        print(f"[CA] 使用证书文件 {args.cacert}", file=sys.stderr)

    if args.limit < 0:
        parser.error("--limit 必须 >= 0（0 = 不限制）")

    records = fetch_all(token, args.ip, args.days, limit=args.limit,
                        proxy=args.proxy, insecure=args.insecure, cacert=args.cacert)
    if args.json:
        # 原始完整 JSON（紧凑、不美化）
        print(json.dumps(records, ensure_ascii=False))
    else:
        # 默认：只提取关注字段，人类可读展示；--link 时附带 link 结构化资源
        print_human(records, show_link=args.link)


if __name__ == "__main__":
    main()
