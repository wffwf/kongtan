#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
Quake 剩余积分查询 Demo（GET /api/v3/user/info）

用法示例:
    python quake_credit_demo.py --api <API_KEY>

    # 也可不传 --api，从环境变量读取（QUAKE_API_TOKEN 或 X_QUAKE_TOKEN）
    python quake_credit_demo.py

    # 批量查询多个 Key（逗号分隔）
    python quake_credit_demo.py --api KEY1,KEY2,KEY3

    # 输出原始完整 JSON
    python quake_credit_demo.py --json

说明:
    - 调用 GET /api/v3/user/info，无需消耗查询积分。
    - credit 为月度/会员可用积分，persistent_credit 为持久积分；
      免费额度用完后 API 查询按 1 条资产 = 1 积分计费，scroll 前可先看余额。
    - code != 0 时打印平台错误信息（如 q3007 积分不足）。
    - --api 传多个 Key（逗号分隔）时逐个查询，便于核对 Key 池余量。
"""
import argparse
import json
import os
import sys

try:
    import requests
except ImportError:
    sys.exit("[!] 缺少依赖 requests，请先执行: pip install requests")

API_URL = "https://quake.360.net/api/v3/user/info"


def fetch_credit(token: str) -> dict:
    """查询单个 Key 的积分信息，返回响应 JSON（code=0 时含 data.credit 等字段）。"""
    headers = {
        "X-QuakeToken": token,
        "Content-Type": "application/json",
    }
    resp = requests.get(API_URL, headers=headers, timeout=30)
    resp.raise_for_status()
    data = resp.json()

    code = data.get("code", -1)
    if code != 0:
        # 不直接退出，把错误原样带回，交由调用方决定（批量时不中断后续 Key）
        return {"code": code, "message": data.get("message", "未知错误")}

    info = data.get("data") or {}
    credit = info.get("credit")
    persistent = info.get("persistent_credit")
    if credit is None:
        return {"code": -1, "message": "响应中未找到 data.credit，请确认接口返回结构"}
    return {
        "code": 0,
        "credit": int(credit),
        "persistent_credit": int(persistent) if persistent is not None else 0,
        "total": int(credit) + (int(persistent) if persistent is not None else 0),
        "username": (info.get("user") or {}).get("username"),
        "ban_status": info.get("ban_status"),
    }


def _mask(token: str) -> str:
    """Key 脱敏展示：仅保留前 8 位，避免完整 token 出现在输出/日志中。"""
    return f"{token[:8]}***" if len(token) > 8 else "***"


def print_result(token: str, result: dict, show_json: bool = False) -> bool:
    """打印单个 Key 的查询结果；返回是否成功。show_json 时输出原始完整 JSON。"""
    if show_json:
        print(json.dumps(result, ensure_ascii=False))
        return result.get("code") == 0

    if result.get("code") != 0:
        print(f"[{_mask(token)}] 查询失败：{result.get('message')} (code={result['code']})")
        return False

    print(f"[{_mask(token)}] 用户: {result.get('username') or '-'}"
          f"  状态: {result.get('ban_status') or '-'}")
    print(f"    可用积分(credit): {result['credit']}")
    print(f"    持久积分(persistent_credit): {result['persistent_credit']}")
    print(f"    合计: {result['total']}")
    return True


def main():
    parser = argparse.ArgumentParser(
        description="Quake 剩余积分查询 Demo（GET /api/v3/user/info）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python quake_credit_demo.py --api KEY1,KEY2 --json",
    )
    parser.add_argument(
        "--api", metavar="KEY",
        help="Quake API Key（X-QuakeToken），多个用逗号分隔；"
             "缺省读环境变量 QUAKE_API_TOKEN / X_QUAKE_TOKEN",
    )
    parser.add_argument(
        "--json", action="store_true",
        help="输出原始完整 JSON（不美化、不脱敏）；默认人类可读格式",
    )
    args = parser.parse_args()

    raw = args.api or os.environ.get("QUAKE_API_TOKEN") or os.environ.get("X_QUAKE_TOKEN")
    if not raw:
        parser.error(
            "未提供 API Key：请用 --api 传入，或设置环境变量 QUAKE_API_TOKEN / X_QUAKE_TOKEN"
        )

    tokens = [t.strip() for t in raw.split(",") if t.strip()]
    if not tokens:
        parser.error("API Key 为空，请检查 --api 或环境变量取值")

    if len(tokens) > 1:
        print(f"共 {len(tokens)} 个 Key，逐个查询：", file=sys.stderr)

    failed = 0
    for i, token in enumerate(tokens, 1):
        if len(tokens) > 1:
            print(f"--- [{i}/{len(tokens)}] ---", file=sys.stderr)
        try:
            result = fetch_credit(token)
        except requests.RequestException as e:
            if args.json:
                print(json.dumps({"code": -1, "message": str(e)}, ensure_ascii=False))
            else:
                print(f"[{_mask(token)}] 请求异常：{e}")
            failed += 1
            continue
        if not print_result(token, result, show_json=args.json):
            failed += 1

    if failed:
        sys.exit(f"[!] {failed}/{len(tokens)} 个 Key 查询失败")


if __name__ == "__main__":
    main()
