#!/usr/bin/env python3
"""Check literal Go mux registrations and the public OpenAPI route inventory."""

import json
from pathlib import Path
import re
import sys

HERE = Path(__file__).resolve().parent
BACKEND = HERE.parent
METHODS = {"get", "post", "put", "patch", "delete", "head", "options", "trace"}

# Keep string literals intact while discarding Go comments and whitespace.
TOKEN = re.compile(r'//[^\n]*|/\*.*?\*/|`[^`]*`|"(?:\\.|[^"\\])*"|\w+|[^\s]', re.S)


def registered():
    routes = set()
    for file in sorted(BACKEND.rglob("*.go")):
        # The worker has a separate, internal mux on port 8081.
        if file in {BACKEND / "cmd/devops/worker.go", BACKEND / "internal/build/controller.go"}:
            continue
        if file.name.endswith("_test.go") or "vendor" in file.parts:
            continue
        tokens = [t for t in TOKEN.findall(file.read_text(encoding="utf-8"))
                  if not t.startswith(("//", "/*"))]
        for i, t in enumerate(tokens):
            if t not in {"Handle", "HandleFunc"} or tokens[i+1:i+2] != ["("]:
                continue
            if i and tokens[i-1] == "func":
                continue
            # api.Handle(m, pattern, h), Handle(m, pattern, h), mux.Handle[Func](pattern, h).
            helper = t == "Handle" and (tokens[i-1] != "." or tokens[i-2] == "api")
            j = i + (4 if helper else 2)
            literal = tokens[j]
            if file == BACKEND / "internal/api/api.go" and literal == "pattern" and t == "HandleFunc":
                continue  # Single forwarding call in api.Handle.
            if not literal.startswith(('"', '`')) or tokens[j+1] != ",":
                raise ValueError(f"{file}: unrecognized registration, expected a literal route")
            route = json.loads(literal) if literal.startswith('"') else literal[1:-1]
            if route in routes:
                raise ValueError(f"duplicate Go registration: {route}")
            routes.add(route)
    return routes


def unique(pairs):
    obj = {}
    for key, value in pairs:
        if key in obj:
            raise ValueError(f"duplicate JSON key: {key}")
        obj[key] = value
    return obj


def documented(doc):
    def resolve(ref):
        if not ref.startswith("#/components/"):
            raise ValueError(f"expected a local component reference: {ref}")
        item = doc
        for part in ref[2:].split("/"):
            item = item[part]
        return item

    def check_refs(node):
        if isinstance(node, dict):
            for key, value in node.items():
                if key == "$ref":
                    resolve(value)
                else:
                    check_refs(value)
        elif isinstance(node, list):
            for child in node:
                check_refs(child)

    if not doc["openapi"].startswith("3.1."):
        raise ValueError("expected OpenAPI 3.1")
    check_refs(doc)
    routes, ids = set(), set()
    for path, item in doc["paths"].items():
        for method, op in item.items():
            if method not in METHODS:
                continue
            route = f"{method.upper()} {path}"
            if op["operationId"] in ids or not op["responses"]:
                raise ValueError(f"{route}: duplicate operationId or empty responses")
            ids.add(op["operationId"])
            params = item.get("parameters", []) + op.get("parameters", [])
            params = [resolve(p["$ref"]) if "$ref" in p else p for p in params]
            names = {p["name"] for p in params if p["in"] == "path" and p.get("required")}
            if names != set(re.findall(r"{([^}]+)}", path)):
                raise ValueError(f"{route}: missing or extra required path parameters")
            routes.add(route)
    return routes


def main():
    doc = json.loads((HERE / "openapi.json").read_text(encoding="utf-8"), object_pairs_hook=unique)
    server, contract = registered(), documented(doc)
    if not server:
        raise ValueError(f"no registered routes under {BACKEND}")
    for route in sorted(server - contract):
        print(f"Missing from OpenAPI: {route}", file=sys.stderr)
    for route in sorted(contract - server):
        print(f"Missing from Go: {route}", file=sys.stderr)
    if server != contract:
        return 1
    print(f"OpenAPI matches {len(server)} Go routes.")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, ValueError, KeyError, TypeError, IndexError) as exc:
        sys.exit(f"Contract check failed: {exc}")
