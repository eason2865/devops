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

The exported operations cover identity, project lookup, build options, Git trigger settings (read only), OCI image registration and lookup, pipeline configuration, runs, stage logs, test results, coverage reports, artifact downloads, checks, release requests, multi-service plans, deployment reports and monitoring. Administration, membership, token issuance and session endpoints are excluded. Access rules can further restrict the available operations. A deny rule wins and unmatched requests are denied. A single `*` matches one path segment. A trailing `/**` includes the named path and its descendants.

For writes, send one unique `Idempotency-Key` per command. Retry a lost response with the original key and identical request body. Submission of a build returns HTTP 202. Poll the project's runs for completion. A release approval records a decision. Deployment reporting records an outcome from a separate executor. ZIP downloads require binary response support in the client.

Project settings writes are console-only. When `builds_paused` is true, new run and rerun requests return HTTP 409. Queued runs continue and cancellation remains available.

Use `q` on the runs collection to search across pages by run ID, pipeline, source, template or digest. Use `view=artifacts` on the runs collection to page over successful builds with an artifact. Use `view=release` for release candidates whose latest check passed. Archive and one-off builds are excluded. Release rows include `check_status`. A failed or missing check blocks a new request, approval, staging download or successful deployment report. A rollback or failure report remains possible. Deployment keys are unique per project and persist beyond the general request cache. Retry with the original identity.

Before mutating a production target, persist a random operation ID and reserve the approved release with `POST /openapi/projects/{id}/releases/{release_id}/claim`. The publisher needs `deployments.report` and an OpenAPI rule allowing this path. Send the approved image and a stable target fingerprint. Retrying the same claim rechecks eligibility, even with the original HTTP key. Use `{operation_id}-{action}-{status}` as the production receipt key. The [production driver](../../docs/production.zh-CN.md) implements recovery for interrupted upgrades.

## CI edit access

Choose **More → Edit access** on an active CI pipeline to limit changes to its definition, name and archive state. Leave **Run access** unrestricted if all project operators should still be able to run it. Give designers `pipeline.view` and `pipeline.edit`. Reserve `project.manage` for people who may also change these lists. Platform administrators are exempt.

The console endpoints below require a browser session with `project.manage` and `pipeline.view`. Both lists use membership IDs, with their own versions. Personal tokens cannot read or manage either list.

| Operation | Under `/api/projects/{id}/` |
| --- | --- |
| Find active non-admin members with view and edit rights | `GET ci_edit_candidates?q=%2342` for membership 42, or a name fragment with optional `cursor` and `limit` |
| Read the edit list | `GET ci_edit_access/{ci}` with `default` or the named pipeline ID |
| Replace the edit list | `PATCH ci_edit_access/{ci}` with a fresh `Idempotency-Key` and the current version |

For the first restriction, send `{"version":"0","member_ids":["42"]}`. Use 1–20 distinct eligible members. To remove the restriction, submit the **current** version with `"member_ids":[]`. On `409 ci_access_changed` reload and compare the current list to the draft before resubmitting. For `422 invalid_ci_members`, check the version and member eligibility. A removed membership remains ineligible after rejoining. Replace the old ID explicitly.

Check `can_edit` and `edit_restricted` in `GET pipelines`. They reflect permissions only. Archived pipelines and unbound defaults remain read-only. The API enforces the list on `PATCH pipeline` and `PATCH pipelines/{pipeline_id}`, including token calls through `/openapi/` and retries with the same key. On `403 ci_edit_forbidden`, keep the draft in the same browser tab and ask a project manager to restore access. Refresh the list and reopen the pipeline. Reloading the browser clears tab drafts.

The edit policy does not change read access, run eligibility, repository binding, CD or pipeline creation. A copy has its own ID and starts without restrictions. Drain older API replicas before enabling lists, install migrations through 057 and their grants, then update the API, Worker and console. Compare `restricted_edit_ci` to `SELECT count(*) FROM ci_edit_policy WHERE cardinality(member_ids)>0` after restoring. Do not roll back to a version that ignores active policies.

## CI run access

A project maintainer can allow everyone with project run rights to run tests and restrict a packaging pipeline to its operators. In **CI pipelines**, choose **More → Run access**. Platform administrators are exempt. Existing, new and copied pipelines start with project grants. Editing or rebinding the same pipeline preserves its list.

Use a console session with both `project.manage` and `pipeline.view`. The following routes have no `/openapi/` equivalents. Use `default` or a named CI ID for `{ci}`.

1. Read `GET /api/projects/{id}/ci_access/{ci}`. A missing policy returns version `"0"` and an empty list.
2. Search `GET /api/projects/{id}/ci_candidates?q=%2342` for membership 42. Name fragments, `cursor` and `limit` are supported. Use the returned **membership IDs**, not user IDs. Candidates are active non-admin members with `pipeline.view` and `pipeline.run`.
3. Send `PATCH /api/projects/{id}/ci_access/{ci}` with a fresh `Idempotency-Key`, the current policy version and 1–20 distinct membership IDs. For example, the first edit might send `{"version":"0","member_ids":["42","63"]}`. To restore project grants, send the current version and an explicit `"member_ids":[]`.

The policy version is independent of the pipeline revision. On `409 ci_access_changed`, read the latest list before editing again. On `422 invalid_ci_members`, check the version format and the selected members. Entries stay in the list with `eligible: false` if a member loses access. Restoring eligibility to the same membership reactivates it. Rejoining the project creates a different ID. Replace stale entries explicitly.

Check `can_run` and `run_restricted` in `pipelines` and `build_options?pipeline_id={ci}`. These are permission hints only. Source, pause and version checks still apply. History exposes `can_rerun`. Manual runs, one-off builds, PAT requests, Git triggers and reruns check the current list, including on request replay. A list denial returns `403 ci_run_forbidden`. Reruns additionally require `pipeline.rerun` and one-off builds require `project.manage`. The list does not govern reading, editing, copying, cancellation or source binding. Check project roles separately.

Drain old API, Worker and Git receiver processes before enabling lists. Apply migrations through 057 and the grants, then update all components. Grant the Git receiver PAT access to `GET /openapi/projects/*/build_options` even for the default pipeline. The receiver checks before fetching and again before updating the binding. A binding update already in progress can complete even if submission is denied. The Worker rechecks queued and active builds. When it observes revocation, the build fails and the Job is cleaned up. Check for side effects before rerunning after access is restored.

Verify `restricted_ci` against `SELECT count(*) FROM ci_run_policy WHERE cardinality(member_ids)>0` after a restore. Keep compatible API and Worker versions while any restrictions exist.

## CD access

Under **Releases → CD pipelines**, use **Edit** and **Request** in the **Access** column. Both lists start empty and can only narrow existing grants. Managing either list requires a console session with `project.manage` and `release.view`. Upgrade through migration 057 and replace all old API replicas before enabling restrictions.

All paths below are relative to `/api/projects/{id}`. Use a numeric CD ID.

| Action | GET candidates | GET or PATCH policy | Required grants |
| --- | --- | --- | --- |
| Edit | `/cd_edit_candidates` | `/cd_edit_access/{cd_id}` | `release.view` and `pipeline.edit` |
| Request | `/cd_request_candidates` | `/cd_request_access/{cd_id}` | `release.view` and `release.create` |

Read the current policy. Submit its version and 1–20 unique membership IDs, for example `{"version":"0","member_ids":["17"]}`, with a new `Idempotency-Key`. Send `[]` for `member_ids` to clear the list. A user rejoining the project gets a new membership ID. Replace stale entries before saving. Resolve `409 cd_access_changed` against the latest version. For `422 invalid_cd_members`, recheck the candidates and grants.

The directory returns `can_edit`, `edit_restricted`, `can_request` and `request_restricted` alongside delivery readiness. Edits include enabling, disabling, renaming and changing a rollout. Request checks include every promotion, external image choices and every service of a plan. One refusal rejects the whole plan. The API rechecks permissions for console and PAT requests, including replays. A list denial returns `403 cd_edit_forbidden` or `403 cd_request_forbidden`. Platform administrators are exempt from both lists.

Each list has its own version. Changes leave existing snapshots, history, withdrawal, approvals and deployment checks intact. A named CD policy does not cover the default target or other pipelines, including copies. Use [environment publishers](#environment-publishers) for target protection.

## Multi-service release plans

Open **Releases → Release plans** to coordinate 2–20 services within one project. A plan has a name of 1–80 characters. Each nonempty array in `waves` is a group that can deploy in parallel. Choose distinct named CD pipelines and distinct environments. Specify the exact stage even for a single-stage pipeline. Each item otherwise uses the existing release request fields and validation, including the current CD and environment versions. A later window must end after all earlier waves can open.

Submit once with `POST /openapi/projects/{id}/release_plans`, a publisher token and an idempotency key. Replace these sample IDs and versions with values from the project. If any item fails validation, the transaction creates no requests.

```json
{
  "name": "API before portal",
  "waves": [
    [
      {"cd_id":"5","cd_version":"1","environment_id":"2","environment_version":"3","target":"staging","run_id":"81","reason":"Publish the new API"}
    ],
    [
      {"cd_id":"6","cd_version":"2","environment_id":"4","environment_version":"1","target":"staging","run_id":"92","reason":"Enable the portal client"}
    ]
  ]
}
```

- `GET /openapi/projects/{id}/release_plans` returns up to 20 plans, newest first. Filter by name or exact number (`q=%2317` for plan 17). Continue with `cursor`. Append `/{plan_id}` for current details. The creation response may be replayed, so refresh before operating.
- A successful submission returns HTTP 201. Review each `items[].release_id` separately. Use **that request ID** for downloads, claims, reports and rollbacks. A single request includes `release_plan_id`, `release_plan_name`, `wave` and `wave_ready` only if grouped. Standalone requests remain available under `/releases`.
- The requester can `POST /openapi/projects/{id}/release_plans/{plan_id}/withdraw` with `{"reason":"Waiting for an updated image"}` to withdraw all pending items. Completed decisions and previous votes remain in history. A withdrawal, rejection or approval timeout blocks the plan.
- Reads require `release.view`. Creation and withdrawal require `release.create`. To enable PAT access, allow the required methods under `/openapi/projects/*/release_plans/**`. Listing and reading a plan also require GET access to the corresponding `/releases` collection. Creating one requires POST access there. Withdrawal requires POST access to every member's `/releases/{release_id}/withdraw` path, including members already reviewed. Deny rules still win, including on retries.

Operators start deployments manually. `wave_ready` covers approvals and prior waves only. A new staging download or production claim still requires the individual publisher, quality, version, promotion and time checks. All requests must be approved, and every earlier service must have a current successful deployment receipt. A production claim marks a service as started. Check workload health separately. Keep one environment ID per physical destination and one writer at a time. The service compares receipts within one project and environment, so aliases, default targets, other projects and out-of-band changes are invisible.

HTTP 409 `batch_blocked` means that approvals or earlier deployments are incomplete. Check for failures, rollbacks or another release at the same destination. Only a full staging release GET admits that account to report success. If an earlier wave was redeployed after admission, a retry may return `batch_stale`. Reconcile any in-flight operation using the original account and journal, then request a new release. Late receipts can be recorded but cannot restore stale evidence. A plan never automatically retries or reverses deployments.

Drain all old API replicas and connections before using plans. Apply migration 057 and its grants and deploy matching API, Worker, console and operator scripts. Older APIs may serve a download before the wave is ready. Once `release_batch` contains rows, keep compatible software and roll forward or restore a verified pre-upgrade backup after reconciling active deployments.

## Environment publishers

In **Releases → Environments**, enable **Restrict publishers** to narrow access for that stage. Leave it off to use project permissions alone. Grant `project.manage` only to trusted maintainers who may change these restrictions.

1. Use the console session with `project.manage` to query `GET /api/projects/{id}/publishers?q=%233`. Use a name fragment or an encoded `#ID`. Follow `next_cursor` until empty. The picker lists active project members with `can_request` (release.view and release.create) or `can_deploy` (release.view, release.download, deployments.view and deployments.report). The same member can do both. Administrators must also have explicit membership. The project response exposes `explicit_member`.
2. Include `"publisher_ids":["3","8"]` in the environment POST or PATCH. Use 1–20 distinct IDs with at least one requester and one deployer. Omit this field to preserve the list on PATCH. An empty array removes the restriction. Null or ineligible members return `422 invalid_publishers`. If all requesters would have to approve their own release, expect `422 publisher_review_conflict`.
3. Read `publishers` on the environment, each CD destination and the release. Each request pins the selected stage's IDs and display names. Permissions are checked live. The list leaves approval, viewing and author withdrawal rules unchanged. Use a named CD on a protected channel. Within the project, avoid duplicate destinations even across channels. Matching resource IDs, known Kubernetes API endpoints or VM hostnames in the same namespace can cause `409 approval_conflict`. Operators must reconcile aliases and local contexts without known endpoints.
4. With a restricted list, only an eligible publisher can request the release, download its approved ZIP, claim production, retrieve sealed credentials or submit a deployment or rollback receipt, according to their project permissions. A staging success requires a prior GET of the approved ZIP by the same account, even without a window. HEAD and ordinary build downloads do not qualify. A new sealed credential download checks the current destination before a claim. After the claim only the original operator may download it for recovery.
5. For `403 not_publisher` or `409 publishers_unavailable`, check the roster, membership and grants. Restore the original account's membership and permissions before retrying a claim or reporting a recovery. To change operators for new work, disable linked CD pipelines, update the environment, re-enable the pipelines and request a new release. Personal tokens use the same checks and need the corresponding allowlist entries, including `GET /openapi/me`. The picker is console-only.

Apply migration 057 and upgrade all API replicas, the console, Worker and operator scripts before restricting publishers. Older APIs can still serve restricted downloads. Old requests retain empty lists. Keep compatible components while any environment or release has a nonempty list.

## Environment approvals

On the console, open **Releases → Environments** and choose the approval policy for each CD stage. Editors need `project.manage`. Use the session-only `GET /api/projects/{id}/approvers?q=%237` for account 7, or search by display name. Follow `next_cursor` to continue. Candidates must be active project members with both `release.view` and `release.approve`. Administrators must also be members to be nominated.

For single-level policies, include both fields in the existing environment POST or PATCH body, for example `"approval_mode":"all","approver_ids":["7","12"]`. Omit both to keep the existing policy on edit or use the project default on creation. Partial fields, nulls, duplicates and ineligible accounts return `422 invalid_approvers`.

| Mode | Account IDs | Decision |
| --- | --- | --- |
| `project` | Empty array | Any eligible project approver can decide. |
| `any` | 1–20 | The first designated reviewer to decide closes the request. |
| `all` | 1–20 | All reviewers must approve. One rejection ends the review. |

A release pins its stage, policy and roster. The requester cannot vote, even as administrator. Use another requester if the sole or a required reviewer would have to approve their own release. For each vote use the existing review endpoint with a fresh idempotency key and the same strategy confirmation required for a single approval. Inspect `status` on HTTP 200. A partial vote returns `pending` and removes the request from that reviewer's inbox. Only `approved` permits a deployment. Read `reviews` for each decision. The final reviewer and note remain empty until the decision is final. A replay returns the original vote receipt, so refresh the release to get current progress.

- `403 not_designated` or `409 already_voted` means this account cannot cast another vote. Refresh the inbox.
- `409 approvers_unavailable` means the policy cannot be satisfied. Check active membership and roles. Each approval in `all` mode rechecks every reviewer. Restore permissions before the deadline, or withdraw the request, disable linked CD pipelines, change the policy, enable the pipelines and submit a new request. Retry `409 release_busy` after the concurrent update completes.
- `409 approval_conflict` means there is another enabled environment for that project, channel, resource and namespace. Disable the duplicate before enabling designated approval. Use one resource per physical destination. Restrict who can edit environments.
- `409 protected_target` means an enabled environment with designated reviewers or publishers blocks default releases for the entire project channel. Read `data.protected_targets` on the CD pipeline list, including when no pipeline exists yet. Use a named CD pipeline and pin the trusted operator to the intended `environment_id`. A normal production claim is checked again on retry, including with the same operation ID. Recovery-only claims, rollbacks and reporting an earlier deployment remain available.

Apply migrations through 057 and update every API replica, Worker, console and operator before enabling designated approvals. Existing environments and requests retain their original policies and votes. Older APIs cannot reconstruct individual votes or inboxes. Keep compatible binaries and scripts when rolling back, or reconcile new writes before restoring a verified earlier backup.

### Sequential approvals

Use **Sequential approval** for ordered reviews of a single release request. CD stages still control which environment receives the build next. Migration 051 introduced sequential approvals. Apply migrations through 057 and update all API replicas, Worker, operator scripts and the web console, then reload open tabs before enabling this mode. Keep compatible software for as long as a sequential environment or release exists. Older consoles cannot display these policies reliably.

In the environment POST or PATCH body, send `approval_mode` and `approval_levels` together. Omit top-level `approver_ids`. Omit all three fields to keep an existing policy unchanged. To return to a single level, send its mode and flat IDs without `approval_levels`. For example, use the following fields to require one QA reviewer followed by both service owners.

```json
{
  "approval_mode": "sequential",
  "approval_levels": [
    {"mode": "any", "approver_ids": ["7", "12"]},
    {"mode": "all", "approver_ids": ["18", "23"]}
  ]
}
```

- Use 2–5 levels with at least one reviewer each and at most 20 people overall. Each account may appear only once. The requester cannot be required to sign at any level.
- Inspect `approval_levels` in the environment, CD destinations and release snapshot. Match IDs to `approvers` and `reviews[].reviewed_by`. A voter never chooses a level. The server uses the first level that still needs approvals. Only its eligible reviewers receive pending work. One rejection closes the entire request.
- A successful vote can leave `status` at `pending`. The deadline applies to the whole request. If another vote advances the level, `409 inactive_approval_level` means the caller is no longer eligible for that step or their turn has yet to start. Refresh the inbox instead of retrying with a fresh key. For a lost response, retry the original idempotency key and request body.
- Before each approval the API rechecks earlier approving accounts. Restore lost permissions if appropriate, or withdraw and resubmit with an updated roster. Before a new deployment the operator also checks the order and completeness of votes against the environment. Existing recovery paths remain available.

## Deployment windows

In **Release requests**, select **Set a deployment window** when creating a request. Enter both times in the displayed local time zone. The console sends UTC instants. The start is inclusive and the end is exclusive. These times apply to one request for one stage. They do not schedule a job or change the environment policy.

For `POST /openapi/projects/{id}/releases`, omit both fields for unrestricted timing or include both with the usual release fields. For example, if the request is submitted on 10 June 2027, the following window admits staging downloads from 01:00 to just before 02:00 UTC on 11 June.

```json
{
  "run_id": "35",
  "target": "staging",
  "reason": "Verify the release during the maintenance window",
  "deploy_from": "2027-06-11T09:00:00+08:00",
  "deploy_until": "2027-06-11T10:00:00+08:00"
}
```

Use whole seconds and an explicit `Z` or `±hh:mm` offset. The start can be in the past if the window is still open. The end must be 1 minute to 720 hours after submission, and the window must be positive and at most 720 hours long. Invalid input returns `422 invalid_deployment_window`. Read both bounds back in UTC. The effective `approval_deadline` is the earlier of the requested approval timeout and the end of the window. Reviewers may approve before it opens. An approved request remains approved after it closes.

The database clock controls admission, even for retries. Early attempts return `409 deployment_window_not_open`. Try again when the window opens. After `409 deployment_window_closed`, submit a new request for any new deployment. An existing deployment can finish, report or roll back after the window closes. Its other gates still apply.

- **Staging** requires an authenticated `GET /openapi/projects/{id}/releases/{release_id}/download` during the window. The API records the release and publisher. A HEAD request or a build artifact download grants no admission. Use the same account to report success or the API returns `409 admission_required`. This record proves admission only. The trusted operator still verifies and applies the artifact.
- **Production** checks each `POST /openapi/projects/{id}/releases/{release_id}/claim`, even with the original idempotency key. Allow time for the final claim after Helm preflight. Continue an existing operation with its original journal and operator identity.
- **Upgrade** through migration 057 and install its grants. Drain all older API replicas and in-flight requests before accepting windows. An earlier API can still serve a staging ZIP outside the window. Do not roll back those replicas while windowed requests exist.

## Approval deadlines and withdrawal

Add `"approval_timeout_minutes": 120` to `POST /openapi/projects/{id}/releases` for a two-hour window. Use a whole number from 1 to 43,200 or omit it to use only the deployment window end, if any. The API rejects null, zero and fractional values. The database clock determines `approval_deadline`. Each stage has its own request. The approval window does not extend an external image permit or limit the lifetime of a completed approval.

To withdraw a pending request, send `POST /openapi/projects/{id}/releases/{release_id}/withdraw` with a new `Idempotency-Key` and a JSON body such as `{"reason":"Incorrect image digest"}`. The reason must contain 1–500 characters after trimming. Only the requester with current `release.create` permission may withdraw. An administrator cannot withdraw on someone else's behalf. Check that the OpenAPI rules allow this method and path.

| Outcome | What to do |
| --- | --- |
| HTTP 200 | Keep the returned `withdrawn` record. Use a fresh key to submit a corrected request. |
| HTTP 403 | Check the token owner, project role and access rules. |
| HTTP 409 `already_reviewed` | Another action or the deadline closed the request. Read its current status. |
| HTTP 409 `release_busy` on resubmission | A concurrent update holds the expired request. Retry after it finishes using the same key and body. |
| HTTP 409 `duplicate_plan` on resubmission | A pending request already holds this destination for the same artifact. |

Use `GET /openapi/projects/{id}/releases?view=history&q=%2319` to check closed request 19. Replaying a successful write returns its original receipt. Both `expired` and `withdrawn` return `closed_at` and empty final review fields. Any votes cast before closure remain in `reviews`. Only `withdrawn` includes `withdraw_reason`. Neither can be approved, downloaded for staging or claimed for production.

Apply migration 049 and its grants, then upgrade every API replica before enabling these operations. Existing pending requests have no deadline. For operational queries, use `release_status(status, approval_deadline)` on `release_plan`. The stored status of an expired request can remain `pending` until the destination is reused. Older APIs do not understand these states and can fail when listing notifications. Once deadlines or withdrawals are in use, roll forward with a compatible API or restore a verified pre-upgrade backup after reconciling subsequent writes.

## One-off builds

A browser session with `pipeline.view`, `pipeline.run` and `project.manage` can select refs for one build. A PAT or push event cannot override sources. Read `build_options` for the chosen CI. Use `GET /api/projects/{id}/repositories?summary=true` for its effective binding, adding `pipeline_id` **only for an independent binding**. Query `?repository_id=…` for each repository's probed refs.

Send `POST /api/projects/{id}/runs` with the saved `template_ref`, `source_ref`, `archive_sha`, the chosen `pipeline_id` and `pipeline_version`. Add `runtime_sources` containing the bound `repository_id`, a full `ref`, its `commit` and `extra_sources`. Each additional entry needs its original ID and alias, a full ref and the corresponding commit. Send an empty array for a single repository. Only the refs and commits can change.

The response pins the chosen commits. A pending run with `runtime_sources` and an empty `sha` is waiting for the connector. Poll using the run ID. Search by branch or tag using `q`. If a ref moved, probe again and confirm a new selection. A failed fetch never falls back to the saved sources. One-off runs cannot be rerun, registered as deployment images or released. To promote a change, sync the reviewed refs to the binding and run a regular build.

Before enabling this flow, drain builds and apply migrations through 057 with updated grants. Upgrade the Job image, Worker and Git connector, then all API replicas and the UI. Never leave an older Worker consuming this queue. Allow for source archives on the delivery volume. When enabled, stack bundle retention reserves separate slots for regular and one-off builds.

## Pipelines and sources

The examples below use the external API prefix for pipeline operations. Use the console prefix `/api/` with a browser session for repository administration.

### Find a delivery record

Pass `q=%2319` to match ID 19 exactly across pages. The ID refers to the build for `runs` (including `view=artifacts`), `checks`, `test_reports` and `coverage_reports`, the release request for `releases`, and the deployment record for `deployments`. Combine it with whitespace-separated literal terms, pipeline filters and a cursor. The server matches all terms case-insensitively. The query accepts up to 200 characters.

For deployments, `environment_id` matches a release environment across its historical versions. The environment ID is scoped to the project.

If a run has `snapshot_unavailable: true`, its stored plan could not be decoded or validated. Metadata and logs remain readable. Do not infer a serial plan from empty groups or reuse the cleared task options. The API disables reruns for this record.

Run logs default to a 16 KiB tail for each task in the current attempt. When `extended` is true, request `GET /openapi/projects/{id}/runs/{run_id}/logs?view=retained` for up to 128 KiB per task. Check `truncated` for omitted earlier output and `complete` for final upload status. Existing logs keep their original limits.

### Task test results

Use `GET /openapi/projects/{id}/test_reports` with `checks.view`. Migration 044 adds no PAT allow rule. To enable both read endpoints, grant `GET /openapi/projects/*/test_reports/**` in the OpenAPI allowlist or narrow it to one project. Deny rules still take precedence. Keep these permissions separate from `pipeline.view`, which grants access to task logs.

The list returns up to 20 summaries per page. Use `cursor`, `pipeline_id`, and `q` as for artifact checks. For example, `?q=%2319` returns task reports for run 19. Use the report's `id` in `GET /openapi/projects/{id}/test_reports/{report}` to fetch its cases. Read `task_status` separately from case counts. A command can exit unsuccessfully after passing every recorded test. Failed builds retain their reported cases even when no ZIP was produced. Artifact checks and release eligibility still apply separately.

The Job collects Go tests, Node.js tests and Site unit tests automatically. Go packages identify suites. Completed parent tests and subtests each count once. Total duration sums case times, including overlapping tests. For Shell, Python, Node.js and Archive build/test scripts, direct the test runner to write one UTF-8 JUnit XML file to `$DEVOPS_JUNIT`. Use a regular file with a single link, a `testsuite` or `testsuites` root and no DTD. An invalid explicit report or a failed or errored case fails the task. Scripts should also return a nonzero exit code on failure.

Limits per task are 1 MiB of XML, 32 levels, 500 cases, 200 characters per case name or suite, 86,400 seconds per case and 512 KiB for the progress message. Go events have a 64 KiB limit per line. If automatic collection is empty, invalid or over the limit, check the task log for a warning. The command exit code still applies. Absence of a report does not establish success. Keep secrets out of names and logs. Only the case name, suite, outcome and duration are stored per case.

### Task coverage gates

Set `min_coverage` in the options of a task instance, as in the [Go example](#configure-tasks). Provide an integer percentage from 0 to 100. Omit the field to disable the gate. Even a threshold of 0 requires a valid report. Missing, invalid, empty or below-threshold coverage fails the task and blocks the build.

| Task | Report source | Unit |
| --- | --- | --- |
| `gotest` | Automatic Go coverprofile | Statements |
| `nodetest`, Site `unit` | Automatic LCOV | Lines |
| `shell`, `python`, `node`, Archive `build` and `test` | Script writes a Go coverprofile, LCOV, Cobertura XML or JaCoCo XML to `$DEVOPS_COVERAGE` | Statements for Go, lines otherwise |

Use a single UTF-8 regular file up to 4 MiB with no additional links. The report must cover a nonempty set of up to 1,000,000,000 measurable units. Merge LCOV records per source before submitting. Cobertura must include the root line counts and JaCoCo must include the report-level `LINE` counter. Keep the JUnit output in a separate file. Only aggregate coverage counts and the format are retained. Review the pipeline and its source before relying on script-generated results.

Read `GET /openapi/projects/{id}/coverage_reports` with `checks.view`. Migration 045 adds no allow rule. To grant PAT access, allow `GET /openapi/projects/*/coverage_reports` or the equivalent path for one project. Use `pipeline_id`, `q` and `cursor` to select up to 20 reports per page, newest ID first. For example, `?q=%2319+lcov` finds LCOV reports for build 19. Only valid reports from the current attempt appear, including those from failed tasks. The API computes `passed` using `covered × 100 ≥ total × min_coverage` without rounding. Read `task_status` separately because a test or command can still fail after meeting the threshold.

### Upgrading report collection

Drain builds and apply migrations through 057 with updated grants. Deploy matching Job and Worker images, then update all API replicas and the console. Verify both report types with a new run. Earlier runs keep their original results without backfilling. A database backup includes both report tables and the restore check prints their counts. Before reverting to a version without coverage support, remove coverage settings from active pipelines and drain builds. Avoid rerunning builds with a saved coverage gate on older versions.

### Select a pipeline and run it

1. Read `GET /openapi/projects/{id}/pipelines`. The active directory includes the default and up to 96 named pipelines, with a limit of 32 per template type. The directory shows compatible pipelines, archive pipelines and pipelines with independent source bindings. Use `archived=true` to list archived pipelines across types in pages of 32, using `next_cursor` for the next request.
2. Read `GET /openapi/projects/{id}/build_options?pipeline_id=7` for the selected pipeline. Use `default` or omit the parameter for the project's default. A named pipeline inherits the project source until it has its own binding. Check `data.independent` for an independent source. A missing or false value indicates that the project binding applies. An archive pipeline always uses `local-archive@1` even when it inherits a site or stack checkout.
3. Send `POST /openapi/projects/{id}/runs` with that same `pipeline_id`, `pipeline_version` from the directory entry's `version`, `template_ref` from `templates[0].ref`, `source_ref` from `sources[0].ref` and `archive_sha` from `sources[0].sha`. The version precondition is optional. The digest is required for manual builds with multiple repositories. On `409 pipeline_changed` or `409 source_changed`, read and confirm the new configuration before resubmitting with a new idempotency key.
4. Filter `GET /openapi/projects/{id}/runs?pipeline_id=7` by the same ID. A rerun keeps the original task settings, variables and source revisions. Check `can_rerun` before requesting it.

### Configure tasks

On a project with a bound source, use `POST /openapi/projects/{id}/pipelines` to create a named CI pipeline. Omit `kind` to follow the project template or set `kind` to `archive` for a standalone archive pipeline. For example, this payload runs a repository script and Go tests in parallel.

```json
{
  "name": "Verify API",
  "kind": "archive",
  "stages": ["shell", "gotest"],
  "groups": [["shell", "gotest"]],
  "task_options": {
    "shell": {
      "name": "Verify inputs",
      "path": "ci/check.sh",
      "timeout_seconds": 60,
      "parameters": {}
    },
    "gotest": {
      "name": "Go unit tests",
      "min_coverage": 80,
      "timeout_seconds": 300,
      "parameters": {}
    }
  }
}
```

Stages run in order. Each stage can have up to three parallel branches. Each branch runs its tasks in sequence and can advance while another branch is still running. The next stage waits for all branches to succeed. A pipeline can have up to 24 task instances. Use suffixes such as `shell.2` for additional instances and retain the unsuffixed task. Key `task_options` by the complete instance ID. Keep credentials out of task parameters.

Use `branches` to specify a list of stages, each containing a list of serial task sequences. In this Site example, the browser check can start as soon as the bundle is ready, independently of the unit tests.

```json
{
  "name": "Test and preview",
  "kind": "site",
  "stages": ["unit", "unit.2", "bundle", "browser"],
  "groups": [["unit", "unit.2", "bundle", "browser"]],
  "branches": [[["unit", "unit.2"], ["bundle", "browser"]]]
}
```

Flattening each stage's branches in order must produce its `groups` entry. The server can derive `groups` when only `branches` and `stages` are provided. Without `branches`, each task in a group runs independently. Omitting both fields gives one task per stage. If a bundle and a browser check share a stage, all bundle and browser tasks in that stage must be on the same branch, with bundles first. To preserve serial dependencies, send the saved `branches` when updating a pipeline. Responses omit it when all branches contain a single task. Runs and reruns keep the topology of the original build.

| Task | Path relative to the selected checkout |
| --- | --- |
| `shell`, `python`, `node` | Required script ending in `.sh`, `.py` or `.mjs`, respectively |
| `files` | Required path to a nonempty file |
| `gotest`, `nodetest` | Optional directory, defaulting to the repository root |

These six tasks accept `source_alias` to select a pinned auxiliary repository. Omit it for the primary repository. Use a relative path without `.`, `..` or `.sources` segments. The API rejects missing aliases with `409 source_alias_missing`. The built-in template tasks always use their predefined entry points.

### Pass files between tasks

Set `task_options[consumer].inputs` to a list of up to eight distinct producer IDs, including any suffix such as `shell.2`. Use an earlier stage or an earlier task on the same branch. An empty list or omitted field means no inputs. The API rejects references to parallel siblings, later tasks, duplicates and unavailable producers.

```json
{
  "name": "Package and verify",
  "kind": "archive",
  "stages": ["shell", "python", "build"],
  "branches": [[["shell", "python"]], [["build"]]],
  "task_options": {
    "shell": {"name": "Package", "path": "ci/package.sh", "timeout_seconds": 120, "parameters": {}},
    "python": {"name": "Verify", "path": "ci/verify.py", "inputs": ["shell"], "timeout_seconds": 60, "parameters": {}},
    "build": {"name": "Archive", "inputs": ["shell"], "timeout_seconds": 60, "parameters": {}}
  }
}
```

For this pipeline, `ci/package.sh` writes to `"$DEVOPS_ARTIFACT"`. After verification succeeds, `.devops/build.sh` can run `cp "$DEVOPS_INPUT_DIR/shell" "$DEVOPS_ARTIFACT"`. The two consumers receive separate copies of the same output. A consumer can run against a different pinned repository.

Scripts (`shell`, `python`, `node`) and Archive CI tasks (`build`, `test`) can produce or consume files. Tests (`gotest`, `nodetest`) can consume them. A referenced producer must write a single nonempty regular file of up to 8 MiB. The primary Archive CI output still has a 1 MiB limit. Missing or invalid files fail the producer. Intermediate files last for the current Job attempt only. The build record stores the dependency IDs. Reruns regenerate the files.

Archive CI reports include `format: binary`. Check `digest_ok` and `archive_ok` for those reports. The ZIP contains a single `artifact.bin` and is excluded from release candidates. With only the tasks listed above, the file contains a JSON task summary. Use the built-in `build` or `test` task for a repository-produced binary.

### Manage source bindings in the console

These operations require a browser session. The MCP export excludes repository management and source removal. Console writes require `X-Requested-With: fetch` and a unique `Idempotency-Key`.

- To pin repositories while creating a pipeline, include `source` in `POST /api/projects/{id}/pipelines`. It takes `repository_id`, `version`, `ref`, `commit` and optional `extra_sources` from the probed repositories. This requires `project.manage` in addition to pipeline view and edit permissions. The console queues the initial sync in the same transaction. PATs cannot set `source`.
- While `source_required` is true, build options are empty. Running the pipeline returns `409 source_required`. The repositories response includes `source_pending` and `source_aliases`. You can edit tasks after a failed sync to remove references to unavailable aliases. Save those edits before retrying with fewer repositories. Project managers can inspect `source_request` and `source_error`, probe and retry the sync. There is no fallback to the project snapshot.
- Read `GET /api/projects/{id}/repositories?pipeline_id=7` to find the explicit remote `binding`. A null binding indicates there is no explicit remote binding for that target. The `active` flag on each row always refers to the default primary repository. Keep the top-level `data.binding_sha` from this lookup for the sync precondition. For the default target this includes an operator-managed snapshot. For an inheriting pipeline it is empty.
- Probe each enabled repository, then submit `POST /api/projects/{id}/repositories/{repository_id}/sync` with the primary repository's `version`, `ref`, `commit`, the target `pipeline_id` and a complete `extra_sources` list. Send the original `binding_sha` in double quotes in `If-Match`, using `If-Match: ""` when no explicit binding exists. A concurrent replacement returns `409 source_changed`. Older clients may omit this header and will only detect target changes after enqueueing. Each of up to eight entries contains `repository_id`, `alias`, `ref` and `commit`. All repository IDs and aliases must be unique. Pass `[]` to remove all auxiliary repositories. An existing multi-repository binding requires an explicit list. A 202 response queues the request. Check the primary row's `state` and `error`. The old binding stays in effect until the new snapshot is published.
- Restore inheritance with `DELETE /api/projects/{id}/pipelines/{pipeline_id}/source`. Send the current `binding.archive_sha` in a quoted header such as `If-Match: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`. A successful request returns 204. On `409 source_busy`, wait for the affected build or sync to finish. On `409 source_changed`, refresh the binding before retrying. The default source must support the current pipeline type and its task aliases.

### Environments and CD pipelines

Read `GET /openapi/projects/{id}/environments` to select environments by ID. Only the console can create or edit environments. The immutable `target` determines the deployment channel. Set `category` to `development`, `test`, `integration`, `uat` or `staging` for the staging channel, or `production` for the production channel. Both channels accept custom labels of 1–32 characters. Omitting the category on create or update uses the target as the label. Disable every CD pipeline that uses an environment before editing it.

Use `POST /openapi/projects/{id}/cd_pipelines` to define an ordered path. For example, this pipeline goes through environments 12 and 18 before reaching 21.

```json
{
  "name": "Integration to production",
  "prerequisite_ids": ["12", "18"],
  "environment_id": "21",
  "enabled": true
}
```

The final `environment_id` is required. Up to 99 distinct staging environments may precede it. The final ID cannot also be a prerequisite. Omit `prerequisite_ids` to create a single-environment pipeline. For `PATCH /openapi/projects/{id}/cd_pipelines/{cd_id}`, include the current `version`. Omitting the list preserves existing prerequisites. Sending `[]` clears them. A new CD version requires fresh deployment evidence.

The `delivery_mode` on an environment or CD pipeline describes the required artifact. For a `stack` or `site` path, filter eligible builds with `runs?view=release&delivery_mode=site` or `delivery_mode=stack`. Production-only paths use `image`. An `unsupported` path is unavailable. Production requires Kubernetes and all non-production stages must accept the same artifact type. Incompatible configurations return `422 unsupported_deployment`. These checks do not test connectivity.

### Resource probes

The [operator probe](../../scripts/resource_probe.py) reads one registered cluster or Linux VM per invocation. The API never connects to an address supplied by a browser. Reports describe the operator's view of the target and do not authorize deployments.

1. Apply migrations through 057 and their grants. Open **Resources → Clusters** or **Virtual machines**, expand a row and check its project, ID, address and current version. Members with `project.manage` or `deployments.view` see summaries and can request details. A member with only `release.view` sees the inventory without probe data.
2. Allow GET and POST on the exact path, such as `/openapi/projects/1/resources/2/probe`. Both bearer operations require `project.manage`. Existing deny rules take precedence. Migration 048 adds no allow rule. Use an account with minimal project access. The token inherits the account's other grants. Rules are global. These operator endpoints are excluded from the MCP tool export.
3. Create one private operator inventory outside the repository. The JSON, token and SSH files should be regular files owned by the operator with mode `0600`. Review changes before updating the local version. The probe refuses disabled or mismatched targets.

For Kubernetes, use a trusted local kubectl context with HTTPS verification, GET on `/version` and list access to Nodes. Proxy URLs, TLS name overrides and skipped verification are rejected. If registration pins an API URL and CA digest, the local settings must match. The operator uses local credentials only. Node names and conditions are visible across the entire target cluster to authorized project readers.

```json
{
  "project_id": "1",
  "resource_id": "2",
  "version": "1",
  "kind": "kubernetes",
  "address": "delivery"
}
```

For Linux, use a hostname or IPv4 address, a non-root SSH login and absolute SSH file paths containing only ASCII letters, digits, dots, underscores, hyphens and slashes. Verify the host key independently before populating known_hosts. Use `[host]:port` for a nonstandard port. The operator uses the specified key without agent forwarding or interactive login. The fixed read-only query needs a POSIX shell, id, uname, awk, df and /proc. It reports OS, architecture, kernel, logical CPUs, total memory and free and total space on the root filesystem.

```json
{
  "project_id": "1",
  "resource_id": "3",
  "version": "1",
  "kind": "vm",
  "address": "web.example.org",
  "user": "operator",
  "port": 22,
  "known_hosts": "/private/known_hosts",
  "identity_file": "/private/id_ed25519"
}
```

Run from the repository root with Python 3.10 or newer, using the forwarded web port (`DEVOPS_PORT` defaults to 18180) or the installed `DEVOPS_CLUSTER_CONFIG` profile. For continuous updates, schedule the command on the operator host every two minutes without overlapping runs.

```sh
python3 scripts/resource_probe.py /private/probe.json < /private/probe.pat
```

Exit 0 means data was reported. Inspect the node list for readiness, scheduling and pressure issues. CPU and memory are allocatable quantities. Exit 1 means a failure code was reported. Verify target identity or permissions before retrying. Exit 2 means the operation was refused or the submission could not be confirmed. Check the inventory, account, rule, network and audit log. Re-run to take a new sample.

The collector uses the GET response's `server_time` as POST `observed_at`. Use a new idempotency key per sample. Samples must be no more than 120 seconds old, no later than server time and newer than the stored sample. Requests over 64 KiB or more than 80 nodes cause the collector to report `too_many_nodes` instead of a partial result. The API keeps one observation per resource. Editing the registration invalidates the previous result. Refresh the resource list to fetch new observations. A result expires after five minutes and remains visible as historical data. Stop scheduled probes when disabling a resource.

### Production rollout strategy

Apply migrations through 057 and upgrade all API replicas, Worker, console and operator scripts before enabling Helm upgrades. Pause production writes during the upgrade and reload open console tabs afterwards. Existing production records and the default pipeline use `canary`. Keep the original operator file unchanged for retries and rollbacks.

Set `rollout_strategy` on a named CD pipeline ending in Kubernetes production. Omitting it on create selects `canary`. When editing an existing production pipeline, omission preserves the strategy. A strategy change creates a new CD revision. Repeat earlier promotions or obtain a permit for that revision.

| Strategy | Trusted operator JSON | Requirements |
| --- | --- | --- |
| `helm` | Supply the [approved Helm binding](#helm-upgrades) and local file paths. | An existing Helm release owns one Deployment and one Service. |
| `rolling` | Set `"rollout_strategy": "rolling"`, set `stable` to the single Deployment name and omit `canary`. | The Service must route exclusively to this Deployment. The driver verifies Pod ownership through ReplicaSets. The Deployment controls surge and availability. |
| `canary` | Set `stable` and `canary` to distinct Deployment names. The strategy field is optional. | Both groups share a Service. Set `track` to `stable` or `canary` in the corresponding selector and Pod labels. Start with zero canary replicas. |

Use active RollingUpdate Deployments, at least one stable replica, HTTP readiness probes and images pinned by digest in the approved repository. Grant get and patch on the named Deployments, get on the Service and list on Pods and EndpointSlices in the target namespace. Rolling updates also require list on ReplicaSets. Pause competing writers.

Copy the strategy into the production release request for both internal builds and permitted external images. Omit it for every staging request. Reviewers must check the snapshot and explicitly send `rolling` or `helm` as `rollout_strategy` when approving those strategies. A missing or different strategy returns `409 strategy_mismatch`. Omit the field for rejections. Send the approved strategy on each production claim and verify the response before changing the cluster. Omission on a request or a legacy response means canary. A mismatched rolling or Helm request or claim returns 409. Receipts inherit the snapshot.

For canary or rolling updates, run `python3 scripts/production.py FILE RELEASE_ID < "$PUBLISHER_TOKEN_FILE"` on the trusted operator host with the [target JSON](../../docs/production.zh-CN.md#执行). Verification failure after the image change triggers an attempt to restore the original image. After interruption, retry with the same file, account, journal and request ID. To revert a rollout, stop the first process and append `--rollback` to the command. Verify the original image and endpoints before resuming traffic management. Keep the upgraded driver for any pending rolling releases.

### Helm upgrades

Use [the Helm driver](../../scripts/helm_release.py) for a named production Kubernetes environment with an existing release. It supports one RollingUpdate Deployment with one container, no init containers, an HTTP readiness probe and one matching Service. Use the same chart name and resource names throughout. Use Helm 4 (tested with 4.3.0) and kubectl in an isolated namespace. The operator needs access to update the Deployment and Service, inspect Pods, ReplicaSets and EndpointSlices, and read and write release Secrets. Pause other writers.

Choose **Helm upgrade** for the final CD stage. Send `rollout_strategy` and the six-field `helm` object below with the CD request. An edit that omits `helm` preserves the existing binding when the strategy stays Helm. Changing the files requires a new CD revision and approval. Production requests, approvals and claims must explicitly send `"rollout_strategy": "helm"` without the `helm` object. The release snapshot supplies the binding.

Use a trusted local chart archive (up to 16 MiB) and complete values file (up to 1 MiB). Review dependencies and templates. Avoid secrets, hooks, extra resources and templates that use randomness, timestamps or live lookups. Server previews and the final write are separate calls. The driver resets values and sets the full approved image reference at `image_key`. Pin both images to digests in the same repository.

Store this private target as `.local/production/helm.json`. Replace placeholders with absolute regular file paths and `sha256:` followed by 64 lowercase hex digits. The console can compute both digests locally without uploading the files.

```json
{
  "project": "12",
  "environment_id": "7",
  "context": "production-cluster",
  "namespace": "shop",
  "stable": "web",
  "container": "web",
  "service": "web",
  "repository": "registry.example.org/shop/web",
  "rollout_strategy": "helm",
  "chart_file": "/srv/releases/web-1.2.3.tgz",
  "values_file": "/srv/releases/production.yaml",
  "helm": {
    "release": "shop",
    "chart": "web",
    "version": "1.2.3",
    "image_key": "image.ref",
    "chart_digest": "sha256:<chart archive digest>",
    "values_digest": "sha256:<values file digest>"
  }
}
```

Preview request 34 to verify approval, files and cluster state and compare image and manifest digests without claiming the release. Then run the upgrade.

```sh
python3 scripts/helm_release.py .local/production/helm.json 34 --preview < "$PUBLISHER_TOKEN_FILE"
python3 scripts/helm_release.py .local/production/helm.json 34 < "$PUBLISHER_TOKEN_FILE"
```

The operator checks the resulting revision, Pod ownership, readiness, image and Service endpoints. A confirmed failed upgrade, readiness timeout or rejected promotion gate triggers an attempt to restore the original revision. To restore manually, stop the previous process and add `--rollback`. Retry interrupted commands with the same account and configuration. Keep the entire `.local/production/claims/` directory, including Helm journals, the original files and the cluster's release history. If revision ownership or manifest checks fail, inspect `helm history` and reconcile the target before retrying. No external database changes are reversed.

### Promote a build

1. Select a ready pipeline from `GET /openapi/projects/{id}/cd_pipelines`. Its `destinations` list contains every environment in order. The top-level environment fields describe the final destination.
2. Choose a checked build from any CI pipeline in the project. Submit one request to `POST /openapi/projects/{id}/releases` per destination. Copy the pipeline's `id` and `version` into `cd_id` and `cd_version`, then set `environment_id`, `environment_version` and `target` from the selected destination. Omitting `environment_id` selects the final destination and still checks all prerequisites. This request starts at environment 12.

   ```json
   {
     "run_id": "45",
     "cd_id": "7",
     "cd_version": "3",
     "environment_id": "12",
     "environment_version": "2",
     "target": "staging",
     "reason": "Verify integration before user acceptance"
   }
   ```

3. Complete approval, deployment and successful reporting for each environment before requesting the next one. Use the same build and CD version throughout. For production, supply the registered image digest and follow the [production claim procedure](../../docs/production.zh-CN.md). If a prior deployment is missing, rolled back, replaced or out of order, the next request returns `409 promotion_required`. Restore the earlier deployment and repeat subsequent steps in order. Release and deployment records preserve the complete path in `cd_path` when available.

Operator-authorized external images are available only for a named CD pipeline with a single production Kubernetes environment. List eligible permits with `GET /openapi/projects/{id}/cd_pipelines/{cd_id}/images`. Use `source: external`, the selected `permit_id` and authorized image, and omit `run_id`.

### Deployment credentials

Remote Git management and project variable editing require a console session. Listing and editing resources and viewing service telemetry require a console session. The [probe endpoint](#resource-probes) also allows a project manager PAT to read one registered target and report a result. By default, Kubeconfig imports retain only the context name. The console can also use the project's `resources/kubeconfig_key` public key to encrypt selected credentials before upload. Only an authorized operator with an approved production release can fetch the encrypted payload from `GET /openapi/projects/{id}/releases/{release_id}/kubeconfig/download`. The private key stays on the deployment host. This download is excluded from the MCP export.
