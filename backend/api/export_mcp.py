#!/usr/bin/env python3
"""Export the Kubernetes Bearer API contract for OpenAPI-to-MCP adapters.

Run from the repository root:
    python3 backend/api/export_mcp.py --output .local/mcp.openapi.json
Without --output, writes the JSON document to standard output.
"""

import argparse
import copy
import json
import re
from pathlib import Path
import sys

from check import HERE, documented, unique

# Explicit method+path allowlist. A new console operation is never opted in
# just because it shares a path prefix or response model with an external one.
PROJECT = "/api/projects/{id}"
ROUTES = {
    "/api/me": ("get",),
    "/api/projects": ("get",),
    PROJECT: ("get",),
    PROJECT + "/build_options": ("get",),
    PROJECT + "/cd_pipelines": ("get", "post"),
    PROJECT + "/cd_pipelines/{cd_id}": ("patch",),
    PROJECT + "/cd_pipelines/{cd_id}/images": ("get",),
    PROJECT + "/environments": ("get",),
    PROJECT + "/git": ("get",),
    PROJECT + "/pipelines": ("get", "post"),
    PROJECT + "/pipelines/{pipeline_id}": ("patch",),
    PROJECT + "/pipeline": ("get", "patch"),
    PROJECT + "/runs": ("get", "post"),
    PROJECT + "/runs/{run_id}/images": ("get", "post"),
    PROJECT + "/runs/{run_id}/logs": ("get",),
    PROJECT + "/runs/{run_id}/cancel": ("post",),
    PROJECT + "/runs/{run_id}/rerun": ("post",),
    PROJECT + "/artifacts/{artifact_id}/download": ("get",),
    PROJECT + "/monitor": ("get",),
    PROJECT + "/checks": ("get", "post"),
    PROJECT + "/test_reports": ("get",),
    PROJECT + "/test_reports/{report}": ("get",),
    PROJECT + "/coverage_reports": ("get",),
    PROJECT + "/release_plans": ("get", "post"),
    PROJECT + "/release_plans/{plan_id}": ("get",),
    PROJECT + "/release_plans/{plan_id}/withdraw": ("post",),
    PROJECT + "/releases": ("get", "post"),
    PROJECT + "/releases/{release_id}/review": ("post",),
    PROJECT + "/releases/{release_id}/withdraw": ("post",),
    PROJECT + "/releases/{release_id}/claim": ("post",),
    PROJECT + "/releases/{release_id}/download": ("get",),
    PROJECT + "/deployments": ("get", "post"),
}


def clean_params(item):
    if "parameters" in item:
        item["parameters"] = [p for p in item["parameters"]
                              if p.get("$ref") != "#/components/parameters/Fetch"]


def dependencies(source, paths):
    """Include referenced component graphs, excluding all unused internal types."""
    result = {}

    def walk(node):
        if isinstance(node, list):
            for child in node:
                walk(child)
        elif isinstance(node, dict):
            for key, child in node.items():
                if key != "$ref":
                    walk(child)
                    continue
                if not child.startswith("#/components/"):
                    raise ValueError(f"unexpected reference {child}")
                group, name = child.removeprefix("#/components/").split("/")
                selected = result.setdefault(group, {})
                if name not in selected:
                    selected[name] = copy.deepcopy(source[group][name])
                    walk(selected[name])
    walk(paths)
    return result


def export(doc, port=18180, *, https_host=None):
    if https_host is not None and (
        len(https_host) > 253 or "." not in https_host or not re.search("[a-z]", https_host)
        or not all(re.fullmatch(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?", part)
                   for part in https_host.split("."))
    ):
        raise ValueError("expected a DNS name without scheme or port")
    if not 1 <= port <= 65535:
        raise ValueError("port must be in 1..65535")
    paths = {}
    for path, methods in ROUTES.items():
        source = doc["paths"][path]
        target = {}
        if "parameters" in source:
            target["parameters"] = copy.deepcopy(source["parameters"])
            clean_params(target)
        for method in methods:
            op = copy.deepcopy(source[method])
            clean_params(op)
            op.pop("security", None)  # Public operations inherit the Bearer requirement.
            target[method] = op
        paths["/openapi/" + path.removeprefix("/api/")] = target

    # Repository binding requires a console session, including during creation.
    source = copy.deepcopy(doc["components"])
    source["schemas"]["CreatePipeline"]["properties"].pop("source")
    new_run = source["schemas"]["NewRun"]
    new_run["properties"].pop("runtime_sources")
    new_run.pop("dependentRequired")
    new_run.pop("not")
    components = dependencies(source, paths)
    bearer = copy.deepcopy(doc["components"]["securitySchemes"]["personalToken"])
    components["securitySchemes"] = {"PersonalToken": bearer}
    components["responses"]["Error401"]["description"] = "缺少有效的个人令牌，或令牌已过期、已撤销、所属账号已停用。"
    components["responses"]["Error403"]["description"] = "账号缺少项目权限，或外部访问规则拒绝此请求。"
    external = {
        "openapi": doc["openapi"],
        "info": {
            "title": "DevOps CI/CD external API",
            "version": doc["info"]["version"],
            "description": (
                "供通过 Kubernetes web 服务连接 DevOps 的 OpenAPI 到 MCP 适配器使用。通过 Authorization 提交 Bearer 个人访问令牌，"
                "令牌继承持有人当前的项目权限。访问规则按请求方法与路径匹配，拒绝优先，无匹配允许规则时拒绝。"
                "路径中的 * 匹配一个路径段，末尾 /** 覆盖当前路径和全部子路径。"
                "写操作必须提供 Idempotency-Key，请求体最大 64 KiB。下载响应为二进制 ZIP。"
            ),
        },
        "servers": [{"url": f"https://{https_host}" if https_host else f"http://127.0.0.1:{port}"}],
        "security": [{"PersonalToken": []}],
        "paths": paths,
        "components": components,
    }
    documented(external)
    return external


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("-o", "--output", type=Path)
    target = parser.add_mutually_exclusive_group()
    target.add_argument("--https-host", help="cluster gateway DNS name")
    target.add_argument("--port", type=int, default=18180, help="forwarded Kubernetes web service port")
    args = parser.parse_args()
    master = HERE / "openapi.json"
    if args.output and args.output.resolve() == master.resolve():
        parser.error("choose a separate output file")
    doc = json.loads(master.read_text(encoding="utf-8"), object_pairs_hook=unique)
    try:
        payload = json.dumps(export(doc, args.port, https_host=args.https_host), ensure_ascii=False, indent=2) + "\n"
    except (ValueError, KeyError) as exc:
        parser.error(f"cannot export external contract: {exc}")
    if args.output:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(payload, encoding="utf-8")
    else:
        sys.stdout.write(payload)


if __name__ == "__main__":
    main()
