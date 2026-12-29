# DevOps

[简体中文](README.zh-CN.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md) · [Apache-2.0](LICENSE)

A local CI/CD lab for exploring how project permissions, build queues and artifact delivery interact. Run a build, revoke the developer’s access, then try to download its ZIP. Stop the worker, submit the same request twice and watch a single queued build finish when the worker comes back.

The Go API and worker share PostgreSQL. A Vue console provides a Chinese-language UI. Docker Compose adds a separate Nginx target for testing static releases and rollback.

![Build details showing the source digest, artifact digest and ZIP download](docs/build.png)

## Quick start

Use a local Docker engine, Go 1.27.2, Node.js 24, pnpm 11.25.0, Bash, curl and OpenSSL. Run on macOS or Linux. The first start downloads dependencies and a PostgreSQL image.

```sh
git clone https://github.com/eason2865/devops.git
cd devops
./local.sh demo
```

Open [the demo](http://127.0.0.1:5173/). It also uses port 8080. The database is temporary and is removed when you press Ctrl+C.

1. Choose **平台管理员** and create a project with **林澈** as its first maintainer.
2. Switch to **林澈** in the sidebar, open **项目成员** and give **周宁** the **开发者** role.
3. Switch to **周宁**, open **构建记录** and select **运行构建**. Expand the successful run to download the ZIP. Compare its SHA-256 digest with the value on screen.

## Persistent sandbox

With Docker Compose v2 or later and Python 3.10+, run these commands from the repository root.

```sh
./scripts/stack.sh up
./scripts/stack.sh status
```

Open [the console](http://127.0.0.1:18180/). Use the generated credential in `.local/secrets/admin` to create a project and assign the maintainer. Sign out and use the respective `maintainer` and `developer` files for the remaining steps. Keep these files private. The database and the [target site](http://127.0.0.1:18181/) persist across `./scripts/stack.sh down` and subsequent starts.

To publish a downloaded sample, compare its digest with the console and replace both arguments below. The release script accepts only a ZIP containing a single regular `index.html`. A mismatched digest stops the release. The target retains one previous page.

```sh
./scripts/site.sh /path/to/site.zip sha256:REPLACE_WITH_DIGEST
./scripts/site.sh rollback
```

## Scope and architecture

```mermaid
flowchart LR
    Browser --> Console[Vue / Nginx]
    Console --> API[Go API]
    API --> DB[(PostgreSQL)]
    Worker[Go worker] <--> DB
    API --> ZIP[Verified ZIP]
    ZIP --> Script[Local release script]
    Script --> Site[Isolated Nginx site]
```

| Area | Current behavior |
| --- | --- |
| Access | Separate project membership, role checks, optimistic edits and authorization checks on retries |
| Builds | Built-in static site, request deduplication, queue recovery, cancellation and reruns with fixed inputs |
| Artifacts | ZIP validation, database digest checks, authenticated downloads and audit records |
| Operations | Liveness and readiness checks, Compose services, persistent volumes and manual rollback |

**Local testing only.** Demo mode allows account switching. The persistent sandbox uses local tokens and HTTP. Keep both modes on loopback. The source digest represents the built-in sample file. External Git repositories, Jenkins, OIDC, production approvals and cluster deployments are outside the current implementation.

## Development

Run `./local.sh verify` with Chrome installed. It starts a disposable database, runs Go race tests, type checks and frontend tests, builds the console and exercises the demo in Chrome. See [CONTRIBUTING.md](CONTRIBUTING.md) for the separate Compose checks.

Licensed under the [Apache License 2.0](LICENSE).
