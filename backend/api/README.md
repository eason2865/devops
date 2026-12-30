# DevOps Kubernetes API contracts

[openapi.json](openapi.json) describes the console API exposed by the Kubernetes `web` Service, including session login and administration. Use the following commands from the repository root to check the console inventory and generate a separate OpenAPI 3.1 document for an OpenAPI-to-MCP adapter.

```sh
python3 backend/api/check.py
python3 backend/api/export_mcp.py --output .local/mcp.openapi.json
uvx openapi-spec-validator .local/mcp.openapi.json
```

The generator needs Python 3.10+ and only the standard library. The last command is optional and uses an external validator. Pass `--port` to change the forwarded port. Omitting `--output` prints the document to stdout. The generated file contains no credentials.

## Connecting to Kubernetes

In the namespace where DevOps is installed, forward the `web` Service to the adapter host. Use the deployed namespace in place of `devops` if needed.

```sh
kubectl --context docker-desktop -n devops port-forward --address 127.0.0.1 service/web 18180:8080
```

Run the OpenAPI-to-MCP adapter separately on the host where this forward is active. Import the generated document and keep the forwarded port consistent with `--port`.

The [cluster profile](../../docs/cluster.zh-CN.md) serves the same routes at the configured HTTPS origin. Pass `--https-host ci.example.org` to export that origin for the adapter. Use the actual DNS name and verify the exported server before providing a token. The loopback export targets the local forward by default.

## Personal tokens

Create a personal access token in the console and configure it in the adapter's secret store as a Bearer token. The server checks the token owner's current grants on each request. Use only the external `/openapi/` routes in the generated document. The internal browser endpoints require a session and reject Bearer credentials.

The exported operations cover identity, project lookup, build options, Git trigger settings (read only), OCI image registration and lookup, pipeline configuration, runs, stage logs, artifact downloads, checks, releases, deployment reports and monitoring. Administration, membership, token issuance and session endpoints are excluded. Access rules can further restrict the available operations. A deny rule wins and unmatched requests are denied. A single `*` matches one path segment. A trailing `/**` includes the named path and its descendants.

For writes, send one unique `Idempotency-Key` per command. Retry a lost response with the original key and identical request body. Submission of a build returns HTTP 202. Poll the project's runs for completion. A release approval records a decision. Deployment reporting records an outcome from a separate executor. ZIP downloads require binary response support in the client.

Project settings writes are console-only. When `builds_paused` is true, new run and rerun requests return HTTP 409. Queued runs continue and cancellation remains available.

Use `q` on the runs collection to search across pages by run ID, pipeline, source, template or digest. Use `view=artifacts` on the runs collection to page over successful builds with an artifact. Use `view=release` for builds whose latest check passed. Release rows include `check_status`. A failed or missing check blocks a new request, approval, staging download or successful deployment report. A rollback or failure report remains possible. Deployment keys are unique per project and persist beyond the general request cache. Retry with the original identity.

Before mutating a production target, persist a random operation ID and reserve the approved release with `POST /projects/{id}/releases/{release_id}/claim`. The publisher needs `deployments.report` and an OpenAPI rule allowing this path. Send the approved image and a stable target fingerprint. Retrying the same claim rechecks eligibility, even with the original HTTP key. Use `{operation_id}-{action}-{status}` as the production receipt key. The [production driver](../../docs/production.zh-CN.md) implements recovery for interrupted upgrades.

## Pipelines and sources

Use `/projects/{id}/pipelines` for named CI pipelines and `/projects/{id}/pipeline` for the default. A pipeline stores ordered groups of up to three parallel tasks. Additional instances have stable suffixes such as `unit.2`. Optional `task_options` are keyed by instance ID. Never supply secrets in task parameters. Pass the selected `pipeline_id` to create or filter runs. Multi-repository submissions must also send `archive_sha` from the selected build source. Run history preserves the exact task settings and source revisions.

Archive CI reports include `format: binary`. Check `digest_ok` and `archive_ok` for those reports. The HTML check does not apply. The ZIP contains a single `artifact.bin` and is excluded from release candidates.

Named CD pipelines target environments. Release creation selects a checked build independently of its CI pipeline. For a named production CD pipeline, list eligible operator permits with `GET /openapi/projects/{id}/cd_pipelines/{cd_id}/images` and choose an authorized digest instead of a build. See [production releases](../../docs/production.zh-CN.md). Remote Git management and project variable editing require a console session. Cluster inventory and service telemetry are console-only. By default, Kubeconfig imports retain only the context name. The console can also use the project's `resources/kubeconfig_key` public key to encrypt selected credentials before upload. Only an authorized operator with an approved production release can fetch the encrypted payload from `GET /openapi/projects/{id}/releases/{release_id}/kubeconfig/download`. The private key stays on the deployment host. This download is excluded from the MCP export.
