#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
MCP 查询 Demo（模拟 AI 客户端调用空探 MCP 端点，测试四查询工具）

对标: Web「MCP 接入」视图生成的客户端配置 JSON：
{
  "mcp": { "servers": { "kongtan": {
      "headers": {"Authorization": "Bearer <token>"},
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp" } } }
}

用法示例:
    # 方式一：直接传 token 与端点
    python mcp_query_demo.py --url http://127.0.0.1:8080/mcp --token <TOKEN> --tool all_query --input zjcloud.com

    # 方式二：粘贴客户端配置 JSON（从 Web「MCP 接入」视图复制），自动解析 url/token
    python mcp_query_demo.py --config '{"mcp":{"servers":{"kongtan":{"headers":{"Authorization":"Bearer xxx"},"type":"http","url":"http://127.0.0.1:8080/mcp"}}}}' --tool assets_query --input example.com

    # 方式三：配置 JSON 存为文件
    python mcp_query_demo.py --config-file mcp.json --tool links_query --input example.com

    # 工具省略时默认 all_query；--json 输出原始 JSON
    python mcp_query_demo.py --token TOKEN --url URL --input 221.178.210.24 --json

    # 管理：查看/重置 MCP token（走控制台 api_key 鉴权）
    python mcp_query_demo.py --admin http://127.0.0.1:8080 --apikey 控制台密码 --show-config
    python mcp_query_demo.py --admin http://127.0.0.1:8080 --apikey 控制台密码 --reset-token

四个工具:
    all_query             明细 URL 去重合并（查询结果 + 其他资产）【默认】
    assets_query          资产视图（归一化去重，最新一轮明细）
    links_query           资源线索（仅站内，资源 URL 去重）
    other_assets_query    其他资产 URL 去重（支持 IP 形式）

输入识别: 含 "://" 按 url 处理（提取 host）；否则按 host/IP 处理。
host 精确命中域名库 → 按精确域名查；否则按域名模糊片段查。
"""
import argparse
import json
import sys

try:
    import requests
except ImportError:
    sys.exit("[!] 缺少依赖 requests，请先执行: pip install requests")

TOOLS = ("all_query", "assets_query", "links_query", "other_assets_query")


def resolve_config(args):
    """从 --config/--config-file/--url+--token 解析出 (mcp_url, token)。"""
    raw = None
    if args.config:
        raw = args.config
    elif args.config_file:
        raw = open(args.config_file, encoding="utf-8").read()
    if raw:
        cfg = json.loads(raw)
        srv = cfg["mcp"]["servers"]["kongtan"]
        return srv["url"], srv["headers"]["Authorization"].removeprefix("Bearer ")
    if not args.url or not args.token:
        sys.exit("[!] 需要提供 --config/--config-file 或 --url + --token（也可 --admin+--apikey 自动获取）")
    return args.url, args.token


def fetch_admin_token(admin, apikey, reset=False):
    """走控制台 API 自动获取/重置 MCP token。"""
    headers = {"Authorization": "Bearer " + apikey}
    if reset:
        r = requests.post(admin.rstrip("/") + "/api/mcp/token/reset", headers=headers, timeout=15)
    else:
        r = requests.get(admin.rstrip("/") + "/api/mcp/config", headers=headers, timeout=15)
    r.raise_for_status()
    d = r.json()
    if not d.get("ok"):
        sys.exit(f"[!] 管理接口失败: {d.get('error')}")
    return d["data"]


def call_mcp(url, token, tool, inp, show_json):
    headers = {
        "Authorization": "Bearer " + token,
        "Content-Type": "application/json",
    }
    body = {"tool": tool, "input": inp}
    r = requests.post(url, headers=headers, json=body, timeout=30)
    if r.status_code == 401:
        sys.exit("[!] 401 未授权：MCP token 无效（是否已在 Web 重置？客户端需同步更新）")
    r.raise_for_status()
    d = r.json()
    if not d.get("ok"):
        sys.exit(f"[!] 查询失败: {d.get('error')}")
    print(f"[MCP] tool={d['tool']}  input(host)={d['input']}  结果数: {len(d['data'])}")
    if show_json:
        print(json.dumps(d["data"], ensure_ascii=False, indent=2))
        return
    for i, item in enumerate(d["data"], 1):
        if tool == "assets_query":
            print(f"  [{i}] {item.get('group_name','-')} | {item.get('domain')} | {item.get('url') or '-'} | "
                  f"{item.get('status_code') or '-'} | {item.get('title') or '-'} | port={item.get('port') or '-'}")
        elif tool in ("links_query", "other_assets_query"):
            print(f"  [{i}] {item.get('url')}")
        else:
            print(f"  [{i}] ({item.get('source')}) {item.get('url')}")
    if not d["data"]:
        print("  （无结果）")


def main():
    parser = argparse.ArgumentParser(
        description="MCP 查询 Demo（模拟 AI 客户端调用空探 MCP 端点）",
        formatter_class=argparse.RawDescriptionHelpFormatter,
        epilog="示例：python mcp_query_demo.py --token TOKEN --url http://127.0.0.1:8080/mcp --tool all_query --input example.com",
    )
    parser.add_argument("--url", metavar="URL", help="MCP 端点地址（如 http://127.0.0.1:8080/mcp）")
    parser.add_argument("--token", metavar="TOKEN", help="MCP token（Bearer）")
    parser.add_argument("--config", metavar="JSON", help="客户端配置 JSON（Web「MCP 接入」复制的完整 JSON）")
    parser.add_argument("--config-file", metavar="PATH", help="客户端配置 JSON 文件")
    parser.add_argument("--tool", choices=TOOLS, default="all_query",
                        help="查询工具（默认 all_query）")
    parser.add_argument("--input", metavar="URL/HOST", help="查询输入：url 或 host/ip（如 example.com、221.178.210.24）")
    parser.add_argument("--json", action="store_true", help="输出原始 JSON 数组")
    parser.add_argument("--admin", metavar="URL", help="控制台地址（配合 --apikey 自动获取/重置 token）")
    parser.add_argument("--apikey", metavar="KEY", help="控制台 api_key")
    parser.add_argument("--show-config", action="store_true", help="查看 MCP 配置（含接入 JSON）后退出")
    parser.add_argument("--reset-token", action="store_true", help="重置 MCP token 后退出（旧 token 立即失效）")
    args = parser.parse_args()

    if args.show_config or args.reset_token:
        if not args.admin or not args.apikey:
            sys.exit("[!] 管理模式需要 --admin 与 --apikey")
        info = fetch_admin_token(args.admin, args.apikey, reset=args.reset_token)
        print("MCP token:", info.get("token"))
        if info.get("access_json"):
            print("\n客户端接入 JSON:")
            print(json.dumps(info["access_json"], ensure_ascii=False, indent=2))
        return

    mcp_url, token = resolve_config(args)
    if not args.input:
        sys.exit("[!] 需要 --input（url 或 host）")

    call_mcp(mcp_url, token, args.tool, args.input, args.json)


if __name__ == "__main__":
    main()
