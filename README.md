# DevOps

[中文](README.zh-CN.md) · [Kubernetes operations](docs/operations.zh-CN.md) · [HTTP API](backend/api/README.md)

DevOps is a bilingual CI/CD console for trusted Kubernetes environments. A project connects pinned Git revisions with versioned CI pipelines, artifacts, quality reports, review decisions and deployment history. Effective permissions determine access to menus and actions. The API enforces the same grants on every request.

For a separate cluster, see the [HTTPS gateway and external PostgreSQL installation](docs/cluster.zh-CN.md). The default installer targets Docker Desktop.

## Release and upgrades

Use an annotated tag for a reproducible source version. Release 1.2.0 requires migrations 001–037. Pause production releases and update every API replica and production driver together. Back up each operator’s production claim journal before the upgrade. Keep the API, worker and build Job toolchain in sync. Before upgrading, [rehearse a database restore](docs/operations.zh-CN.md#验证备份) and review the [migration notes](docs/migrations.zh-CN.md). On Docker Desktop, [back up delivery data](docs/operations.zh-CN.md#同时备份交付文件) with `python3 scripts/backup.py --include-delivery`. Back up secrets, images and external storage separately.

## Start locally

Use a single-node Docker Desktop Kubernetes cluster with context `docker-desktop`, node `desktop-control-plane`, native sidecar support, a default StorageClass and the local Docker engine. Install Git, Bash, Make, OpenSSL, Python 3.10+, Go as specified in [go.mod](backend/go.mod), Node.js 24, pnpm 11 and kubectl with Kustomize. The local driver requires macOS or Linux.

```sh
make verify contract guards manifests
make up
make status
make forward
```

Open [the console](http://127.0.0.1:18180). The foreground port forward binds to loopback. Initial sign-in credentials are private files under `.local/k8s/secrets/`. Use `admin` to create a project and assign a maintainer. Use the separate `maintainer`, `developer` and `tester` identities to manage membership, build or review according to their assigned roles. The built-in platform administrator has full access to all projects. Ordinary users need membership. Nobody can approve their own release. No projects are seeded.

## Run a pipeline

After creating a project, assign the developer the developer and publisher roles, and assign the reviewer the tester and approver roles. Replace the numeric arguments with actual project and release IDs.

```sh
python3 scripts/runner.py bind 1 stack
```

Binding snapshots the current Git HEAD. Rebind after a commit. The worker dispatches Kubernetes Jobs from PostgreSQL. No workstation daemon is required. Start a run in the console, inspect stage results, verify the artifact under **Pipelines → Quality reports**, submit a staging request and obtain a separate review.

Open the account menu at the bottom of the sidebar and select **Personal access tokens**. Use a publisher's personal access token on standard input to promote the approved images. Keep the forward running. The second command restores the recorded previous images.

```sh
python3 scripts/deliver.py 1 1 < "$PUBLISHER_TOKEN_FILE"
python3 scripts/deliver.py 1 1 --rollback < "$PUBLISHER_TOKEN_FILE"
```

## Operating model

- Kubernetes runs the Vue/Nginx gateway, Go API, worker, PostgreSQL StatefulSet and migration Jobs in namespace `devops`. Only the gateway needs port forwarding.
- The API and worker run the same backend image with different commands and database credentials. Ephemeral build Jobs use a separate toolchain image. The operator binds trusted sources and promotes the approved artifacts using Docker and kubectl. Never bind an untrusted repository. Keep the local archives, build receipts and Docker images for as long as rollback is required.
- Admins can create ordinary accounts and rotate their console credentials in Users. New accounts have no project access until a maintainer assigns roles. Resetting a credential revokes all active sessions and personal tokens for that user.
- From Projects, edit a project to rename it or pause new builds and reruns. Existing jobs continue and remain cancelable.
- Each project can have multiple CI and CD pipelines. Bind one main repository and up to eight additional repositories. Drag stages, add parallel tasks and double-click a task to set its name, timeout and non-secret parameters. Filter runs, artifacts and checks by CI pipeline. Filter releases and deployments by both CI and CD. A single build can have pending requests for different environments.
- Paste or import a Kubeconfig under Resources. By default only the context name is saved. Optionally encrypt the selected credentials in the browser for [production rollouts](docs/production.zh-CN.md). Back up the operator key in `.local/k8s/secrets/deployment.pem` separately from the database.
- Register clusters or VMs under Resources. Configure environments under Releases and assign each named CD pipeline an environment. Select an eligible build at release time. Service health shows authorized workloads, Pods, node names and warnings.
- Run history includes the last 16 KiB per stage for new builds. Release requests, approval, staging downloads and successful deployment reports require the latest check of the exact artifact to pass. Retrying an interrupted rollout reconciles the saved Pod templates before reporting the outcome.
- Use the local staging driver or an operator-run [Kubernetes production rollout](docs/production.zh-CN.md) with an approved OCI digest, a canary replica and readiness-based rollback.
- Optional operator tools include [Jenkins, Redis, S3 and BuildKit](docs/tools.zh-CN.md).
- Use [Archive CI](docs/archive.zh-CN.md) to run trusted repository scripts and download one file up to 1 MiB. These artifacts cannot be promoted to deployments.
- Manage [remote Git repositories](docs/git.zh-CN.md) and [project variables](docs/variables.zh-CN.md). Named production CD pipelines can also deploy [operator-approved external OCI digests](docs/production.zh-CN.md) independently of CI.
- Optional integrations include [OIDC and OCI registries](docs/integrations.zh-CN.md), [signed GitHub push triggers](docs/git.zh-CN.md) and [versioned pipeline steps](docs/pipeline.zh-CN.md).
- Overview shows 24-hour build results, duration including queue time, and the current queue. An optional Grafana link carries the project and time range. The bell opens the searchable message center. Announcements support Markdown formatting and preview. The account menu lets users manage multiple personal tokens. Administrators can search the audit log by actor, operation, request ID, status and time range. The [external API](backend/api/README.md) can be exported for an MCP adapter.

This is a single-node installation. A public ingress, a hosted identity provider, highly available database and remote build isolation are outside this deployment. See [Security](SECURITY.md) before use.

[Contributing](CONTRIBUTING.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Apache License 2.0](LICENSE)
