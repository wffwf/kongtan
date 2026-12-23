#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
link_resources 导入 Demo（从原始响应归档解析 link/路径资源 → 入库 link_resources 表）

对标: quake_fetch_demo.py 的 --link / extract_link_urls 逻辑（service.http.link 结构化提取）
表结构: DATABASE.md §2.10 link_resources（修订版：无 md5；first/last_seen 取记录的 Quake time）

用法示例:
    # 回填全部归档（遍历 raw_path 非空的 query_history，解压解析入库）
    python link_resources_import.py --db ../app/dist/domains.db

    # 只回填指定域名的归档
    python link_resources_import.py --db ../app/dist/domains.db --domain zjcloud.com

    # 指定归档目录（默认取 db 同目录的 raw/）
    python link_resources_import.py --db domains.db --raw-dir ./raw

    # 试运行（解析并统计，不写库）
    python link_resources_import.py --db domains.db --dry-run

说明:
    - 数据来源：query_history.raw_path 指向的归档（raw/{platform}/{域名}/{id}.json.gz）。
      仅处理 Quake 归档（对象数组，含 service.http.link 结构）；FOFA 归档（数组的数组）跳过。
    - 提取内容：service.http.link.{img,other,iframe,script,任意类别} 的资源 url（兼容
      link 为 list/字符串/任意层含 url 键），外加 http_path / url_load 两个路径类字段。
    - is_inner 归属判定（本地逻辑，Quake 平台的 is_inner 已弃用——其口径是"引用关系"
      而非资产归属，如 beian.miit.gov.cn 被判站内）：资源 URL 的 host 是否落在所属域名
      （domains.domain）的域树内（相等或以其为后缀）→ 站内；否则站外。
      data: 内联资源判站内；http_path/url_load 路径天然站内；无法解析 host 判站外。
    - first_seen / last_seen：取**所在记录的 Quake time**（平台采集时间，非本地写入时间）；
      UPSERT：同 (domain_id, source_url, category, url) 冲突仅刷新 last_seen（取更晚的 time）。
    - md5 不入库（定稿）；幂等：重复运行不产生重复行。
"""
import argparse
import gzip
import json
import os
import sqlite3
import sys
from urllib.parse import urlparse

# Quake 归档的已知资源类别（其余未知类别键按原样入库）
KNOWN_CATEGORIES = {"img", "other", "iframe", "script"}


def deep_get(obj, path, default=None):
    """按点分路径逐层取值（对齐 quake demo deep_get）。"""
    node = obj
    for key in path.split("."):
        if not isinstance(node, dict):
            return default
        node = node.get(key)
        if node is None:
            return default
    return node


def extract_links(rec):
    """从一条 Quake 记录提取资源线索（移植 quake_fetch_demo.py::extract_link_urls + 路径字段）。

    返回 [{"category", "url", "is_inner"}]；url 去重（保序）。
    """
    results, seen = [], set()

    def push(cat, item):
        u = item.get("url") if isinstance(item, dict) else item
        if not (isinstance(u, str) and u.strip()) or u in seen:
            return
        seen.add(u)
        results.append({
            "category": cat,
            "url": u,
            "is_inner": item.get("is_inner") if isinstance(item, dict) else None,
        })

    def walk(node, cat="?"):
        if isinstance(node, dict):
            if "url" in node:
                push(cat, node)
            for k, v in node.items():
                if k == "url":
                    continue
                if isinstance(v, (dict, list)):
                    walk(v, k)  # 子键名作为类别（img/other/iframe/script 或其它键）
        elif isinstance(node, list):
            for it in node:
                walk(it, cat)
        elif isinstance(node, str):
            push(cat, node)  # item 直接就是 url 字符串

    link = deep_get(rec, "service.http.link")
    if link is not None:
        walk(link, "other")

    # 路径类字段：http_path / url_load（非完整 URL 也入库，category 区分）
    for field, cat in (("service.http.http_path", "http_path"),
                       ("service.http.url_load", "url_load")):
        v = deep_get(rec, field)
        if isinstance(v, str) and v.strip() and v not in seen:
            seen.add(v)
            results.append({"category": cat, "url": v, "is_inner": True})  # 路径天然站内
        elif isinstance(v, list):
            for item in v:
                if isinstance(item, str) and item.strip() and item not in seen:
                    seen.add(item)
                    results.append({"category": cat, "url": item, "is_inner": True})
    return results


def judge_inner(resource_host, owner_domain):
    """is_inner 归属判定：资源 host 是否落在所属域名（domains.domain）的域树内。
    基准是所属域名（不是记录自身的 host），天然适配任意子域形态：
      host=www.domain.com 资源=img.path.domain.com → 站内
      host=path.domain.com 资源=img.domain.com     → 站内"""
    rh = (resource_host or "").lower()
    od = (owner_domain or "").lower()
    if not rh or not od:
        return 0
    return 1 if (rh == od or rh.endswith("." + od)) else 0


def parse_time(raw):
    """Quake time 归一化为 ISO 秒级 UTC（2026-09-23T14:21:37.016Z → 2026-09-23T14:21:37Z）。"""
    if not raw:
        return None
    return raw[:19] + "Z" if len(raw) >= 19 and raw.endswith("Z") else raw


def iter_archive_files(conn, raw_dir, domain):
    """遍历 raw_path 非空的轮次，yield (history_id, domain_id, domain_name, platform, 归档绝对路径, source_url 集)。"""
    sql = """SELECT h.id, h.domain_id, d.domain, h.platform, h.raw_path
             FROM query_history h JOIN domains d ON d.id = h.domain_id
             WHERE h.raw_path IS NOT NULL AND h.raw_path <> ''"""
    args = []
    if domain:
        sql += " AND d.domain = ?"
        args.append(domain)
    for hid, did, dname, platform, rel in conn.execute(sql, args):
        if platform != "quake":
            continue  # FOFA 归档无数组对象结构，跳过
        path = os.path.join(raw_dir, rel.replace("/", os.sep))
        if not os.path.exists(path):
            print(f"[跳过] 归档不存在: {rel}", file=sys.stderr)
            continue
        yield hid, did, dname, path


def main():
    parser = argparse.ArgumentParser(
        description="link_resources 导入 Demo（原始归档 → link_resources 表）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python link_resources_import.py --db domains.db --domain zjcloud.com --dry-run",
    )
    parser.add_argument("--db", required=True, help="SQLite 数据库路径（domains.db）")
    parser.add_argument("--raw-dir", help="归档目录（默认 <db 所在目录>/raw）")
    parser.add_argument("--domain", help="只处理指定域名的归档")
    parser.add_argument("--dry-run", action="store_true", help="只解析统计，不写库")
    args = parser.parse_args()

    db_dir = os.path.dirname(os.path.abspath(args.db))
    raw_dir = args.raw_dir or os.path.join(db_dir, "raw")
    if not os.path.isdir(raw_dir):
        sys.exit(f"[!] 归档目录不存在: {raw_dir}")

    conn = sqlite3.connect(args.db)
    conn.execute("PRAGMA foreign_keys = ON")
    if conn.execute("SELECT name FROM sqlite_master WHERE name='link_resources'").fetchone() is None:
        sys.exit("[!] link_resources 表不存在——请先用新版本程序启动一次（迁移 v3 自动建表）")

    total_new, total_upd, total_skip = 0, 0, 0
    processed = 0
    dry_rows = []

    for hid, did, dname, path in iter_archive_files(conn, raw_dir, args.domain):
        try:
            records = json.loads(gzip.open(path).read())
        except Exception as e:
            print(f"[跳过] 解析失败 {path}: {e}", file=sys.stderr)
            continue
        if not isinstance(records, list):
            continue  # FOFA（数组的数组）等非对象结构跳过
        processed += 1

        for rec in records:
            links = extract_links(rec)
            if not links:
                continue
            qtime = parse_time(rec.get("time"))
            # source_url：优先记录自身的 service.http.host 拼上下文，否则取该域名任一已入库明细 url
            source_url = deep_get(rec, "service.http.url") or deep_get(rec, "url") or deep_get(
                rec, "service.http.host") or (src_urls[0] if src_urls else None)

            for lk in links:
                # is_inner：本地归属判定（Quake 平台值弃用）
                url = lk["url"]
                if url.lower().startswith("data:"):
                    iv = 1  # data: 内联资源，不指向外部域
                elif "://" in url:
                    rh = urlparse(url).hostname or ""
                    iv = judge_inner(rh, dname)
                else:
                    iv = 1  # 非完整 URL（路径类）天然站内
                if args.dry_run:
                    dry_rows.append((dname, lk["category"], lk["url"][:60], iv, qtime))
                    continue
                # UPSERT：冲突刷新 last_seen（取更晚 time）
                cur = conn.execute(
                    """SELECT id, last_seen FROM link_resources
                       WHERE domain_id=? AND (source_url IS ? OR source_url=?) AND category=? AND url=?""",
                    (did, source_url, source_url, lk["category"], lk["url"])).fetchone()
                if cur is None:
                    conn.execute(
                        """INSERT INTO link_resources
                           (domain_id, history_id, source_url, category, url, is_inner, first_seen, last_seen)
                           VALUES (?,?,?,?,?,?,?,?)""",
                        (did, hid, source_url, lk["category"], lk["url"], iv, qtime, qtime))
                    total_new += 1
                else:
                    if qtime and (not cur[1] or qtime > cur[1]):
                        conn.execute("UPDATE link_resources SET last_seen=? WHERE id=?", (qtime, cur[0]))
                    total_upd += 1

    if args.dry_run:
        print(f"[dry-run] 处理归档 {processed} 个，解析资源 {len(dry_rows)} 条（未写库）")
        for r in dry_rows[:10]:
            print("  样例:", r)
    else:
        conn.commit()
        print(f"[完成] 处理归档 {processed} 个 | 新增 {total_new} 条 | 刷新 {total_upd} 条")
        n = conn.execute("SELECT COUNT(*) FROM link_resources").fetchone()[0]
        print(f"[库内] link_resources 总行数: {n}")
    conn.close()


if __name__ == "__main__":
    main()
