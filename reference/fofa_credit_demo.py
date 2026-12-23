#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
FOFA 账户余额/配额查询 Demo（对标 quake_credit_demo.py，GET /api/v1/info/my）

用法示例:
    python fofa_credit_demo.py --key <KEY>

    # 缺省读环境变量 FOFA_KEY
    python fofa_credit_demo.py

    # 批量查询多个 Key（逗号分隔）
    python fofa_credit_demo.py --key KEY1,KEY2,KEY3

    # 输出原始完整 JSON
    python fofa_credit_demo.py --json

说明:
    - 调用 GET /api/v1/info/my，查看账号状态、F币/F点、剩余免费F点、
      API 月度剩余查询次数与剩余返回数量。对应 Quake 的 /api/v3/user/info（credit/persistent_credit）。
    - FOFA 计费要点：API 每次查询消耗 1 次"月度查询次数"；返回数据量消耗"月度返回数量"配额，
      涉及付费字段按 F 点计费（consumed_fpoint/required_fpoints）。该接口本身不消耗查询次数。
"""
import argparse
import json
import os
import sys

try:
    import requests
except ImportError:
    sys.exit("[!] 缺少依赖 requests，请先执行: pip install requests")

API_URL = "https://fofa.info/api/v1/info/my"


def api_url(base=None):
    base = base or os.environ.get("FOFA_BASE_URL", "https://fofa.info")
    return base.rstrip("/") + "/api/v1/info/my"


def fetch_credit(key: str, base: str = None) -> dict:
    """查询单个 Key 的账户信息，返回规范化结果。"""
    params = {"key": key}
    resp = requests.get(api_url(base), params=params, timeout=30)
    resp.raise_for_status()
    data = resp.json()

    if data.get("error"):
        return {"code": -1, "message": data.get("message") or "未知错误"}
    return {
        "code": 0,
        "username": data.get("username"),
        "email": data.get("email"),
        "isvip": data.get("isvip"),
        "vip_level": data.get("vip_level"),
        "fcoin": data.get("fcoin"),                    # F币
        "fofa_point": data.get("fofa_point"),          # F点
        "remain_free_point": data.get("remain_free_point"),  # 剩余免费F点
        "remain_api_query": data.get("remain_api_query"),    # API 月度剩余查询次数
        "remain_api_data": data.get("remain_api_data"),      # API 月度剩余返回数量
        "total_point": (data.get("fofa_point") or 0) + (data.get("remain_free_point") or 0),
    }


def _mask(key: str) -> str:
    """Key 脱敏展示：仅保留前 8 位，避免完整 key 出现在输出/日志中。"""
    return f"{key[:8]}***" if len(key) > 8 else "***"


def print_result(key: str, result: dict, show_json: bool = False) -> bool:
    if show_json:
        print(json.dumps(result, ensure_ascii=False))
        return result.get("code") == 0

    if result.get("code") != 0:
        print(f"[{_mask(key)}] 查询失败：{result.get('message')} (code={result['code']})")
        return False

    vip = f"VIP{result['vip_level']}" if result.get("isvip") else "普通用户"
    print(f"[{_mask(key)}] 用户: {result.get('username') or '-'}  邮箱: {result.get('email') or '-'}  等级: {vip}")
    print(f"    F币(fcoin): {result['fcoin']}  F点(fofa_point): {result['fofa_point']}  剩余免费F点: {result['remain_free_point']}")
    print(f"    API 月度剩余查询次数: {result['remain_api_query']}  月度剩余返回数量: {result['remain_api_data']}")
    print(f"    F点合计: {result['total_point']}")
    return True


def main():
    parser = argparse.ArgumentParser(
        description="FOFA 账户余额/配额查询 Demo（GET /api/v1/info/my）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python fofa_credit_demo.py --key KEY1,KEY2 --json",
    )
    parser.add_argument("--key", metavar="KEY",
                        help="FOFA API Key，多个用逗号分隔；缺省读环境变量 FOFA_KEY")
    parser.add_argument("--json", action="store_true",
                        help="输出原始完整 JSON（不美化、不脱敏）；默认人类可读格式")
    parser.add_argument("--base", metavar="URL",
                        help="API 基地址（默认 https://fofa.info；测试可用环境变量 FOFA_BASE_URL）")
    args = parser.parse_args()

    raw = args.key or os.environ.get("FOFA_KEY")
    if not raw:
        parser.error("未提供 API Key：请用 --key 传入，或设置环境变量 FOFA_KEY")

    keys = [t.strip() for t in raw.split(",") if t.strip()]
    if not keys:
        parser.error("API Key 为空，请检查 --key 或环境变量取值")

    if len(keys) > 1:
        print(f"共 {len(keys)} 个 Key，逐个查询：", file=sys.stderr)

    failed = 0
    for i, key in enumerate(keys, 1):
        if len(keys) > 1:
            print(f"--- [{i}/{len(keys)}] ---", file=sys.stderr)
        try:
            result = fetch_credit(key, args.base)
        except requests.RequestException as e:
            if args.json:
                print(json.dumps({"code": -1, "message": str(e)}, ensure_ascii=False))
            else:
                print(f"[{_mask(key)}] 请求异常：{e}")
            failed += 1
            continue
        if not print_result(key, result, show_json=args.json):
            failed += 1

    if failed:
        sys.exit(f"[!] {failed}/{len(keys)} 个 Key 查询失败")


if __name__ == "__main__":
    main()
