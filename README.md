# DevOps

[简体中文](README.zh-CN.md) · [Architecture](#architecture) · [CI workflow](#ci-workflow) · [Production CD workflow](#production-cd-workflow) · [Quick start](#quick-start) · [HTTP API](backend/api/README.md)

DevOps is an open-source, self-hosted CI/CD console for Kubernetes with English and Chinese interfaces. Trace a deployment back to its image, reviewer, build artifact and Git commits, or open a failed build to inspect the logs for the task that failed.

A project can have multiple CI and CD pipelines. **CI defines the build, CD orders the environments, and a release request pins the version to deploy.** Start from a built-in template or a blank pipeline. Each stage requires its own request and approval. Promotion requires successful deployments of the same build to all earlier environments in order. A single-stage production CD pipeline can also deploy a permitted external OCI image independently of CI.

| Workflow | What you can do in the console |
| --- | --- |
| Build | Select Git repositories, arrange sequential and parallel tasks, inspect stage status, logs and artifacts |
| Release | Verify artifacts, register image digests, request and review releases, track deployment and rollback results |
| Inspect infrastructure | [Probe a Kubernetes cluster or Linux VM](backend/api/README.md#resource-probes), check node readiness and capacity, investigate connection errors |
| Troubleshoot | Check 24-hour build results and queue depth, inspect Pods by service or node, and review warning events |
| Manage access | Assign project roles, configure variables, manage personal access tokens and OpenAPI rules, and search the audit log |

When creating or copying a pipeline, inherit the project sources or pin one primary repository and up to eight additional repositories. A new independent pipeline can run after its first successful sync. You can keep a draft when leaving the editor in the same tab. Refreshing, closing the tab or signing out clears it.

To test a change across repositories, open **Runs**, start a build and select **Choose branches or tags for this run**. Select a revision for each bound remote. The run records the exact commits, while the next regular build uses the saved sources. One-off artifacts support download and verification only. See [one-off builds](backend/api/README.md#one-off-builds).

Search for `#19` in runs, artifacts or checks to find build 19 exactly. The same syntax matches the request ID in releases and the deployment ID in deployments. Select a build number to inspect task parameters. Use the log icon beside a task to open its output.

## Architecture

The default installation runs in the `devops` Kubernetes namespace. Browsers and API clients reach the API through Nginx. Builds run inside the cluster. A trusted operator host initiates deployments.

```mermaid
flowchart TB
    UI["Browser · Vue console"] -->|/api/| Web["Nginx gateway"]
    Client["API clients · PAT"] -->|/openapi/| Web
    Operator["Operator host"] -->|/openapi/| Web
    Operator -->|Probe, deploy or roll back| Target["Target environment"]
    Web --> API["Go API"]
    API <--> DB[("PostgreSQL")]
    Git["Optional Git connector"] <--> Worker["Go worker"]
    Worker <--> DB
    Worker <--> Job["Build Job"]
    Worker <--> PVC[("Delivery volume")]
    classDef core fill:#e4f6fc,stroke:#1987a7,color:#0b425a
    class API,Worker core
```

- **API and worker** run the same Go image with separate `server` and `worker` commands and database credentials. The API checks permissions and records requests. The worker claims builds from PostgreSQL. An optional Git connector fetches source from authorized remote repositories.
- **Build Jobs** run once per attempt. A sidecar fetches source from the worker and sends back progress, logs and results. PostgreSQL stores run records, log tails and downloadable ZIPs. The worker's persistent volume holds source archives, build bundles and log files.
- **Release operators** run a driver that reads an approved request, updates the target and reports the outcome to the API. Approval alone never starts a deployment. Build Jobs do not need deployment credentials.

## CI workflow

This example uses the Kubernetes CI template for this repository. Group the three checks in one stage, then build the backend and frontend in parallel in the next stage. Every task in a stage must succeed before the next stage starts.

```mermaid
flowchart LR
    Source["Source snapshot"] --> Verify["Go and TypeScript"]
    Source --> Contract["API contracts"]
    Source --> Guards["Script syntax"]
    Verify --> Gate{"All pass?"}
    Contract --> Gate
    Guards --> Gate
    Gate -->|Yes| Backend["Build backend"]
    Gate -->|Yes| Frontend["Build frontend"]
    Gate -->|No| Failed["Record failure"]
    Backend --> Archive["Archive outputs"]
    Frontend --> Archive
    classDef task fill:#e4f6fc,stroke:#1987a7,color:#0b425a
    class Verify,Contract,Guards,Backend,Frontend task
```

Each run pins the Git commits, source archive digest and pipeline version. A saved, named CI pipeline can inherit the project sources or pin a primary repository and up to eight additional repositories. Each stage supports up to three parallel branches. Chain tasks within a branch to run them in order while the other branches continue independently. Double-click a task to configure its inputs, timeout and non-secret parameters.

| Template | Use case | Output |
| --- | --- | --- |
| Kubernetes CI (`stack`) | Build the Go backend and Vue frontend in this repository | Application bundle and ZIP manifest |
| Site (`site`) | Test, build and verify a single-page site | ZIP containing `index.html` |
| [Archive CI](docs/archive.zh-CN.md) (`archive`) | Combine Shell, Python and Node.js scripts, Go and Node.js tests, and file checks | ZIP with a run receipt or a single file, for verification and download only |

All three templates support the six reusable tasks listed under Archive CI. Each reusable task runs on its own copy of the selected repository. A script can [pass a file to downstream tasks](backend/api/README.md#pass-files-between-tasks) in the same branch or in later stages, including tasks from another repository. Each consumer gets a private copy. See [pipeline configuration](docs/pipeline.zh-CN.md) and [Job execution](docs/jobs.zh-CN.md).

Use **More → Run access** on a CI pipeline to [limit who can start and rerun it](backend/api/README.md#ci-run-access). The same restriction applies to personal tokens and Git triggers. Choose [**More → Edit access**](backend/api/README.md#ci-edit-access) separately to limit changes to the definition, name and archive state. Each new or copied pipeline starts with project permissions.

### Test results

Open **Pipelines → Quality reports → Test results** to see cases by pipeline, build and task. Select a build number to locate the task, then use its log icon. Reports survive failed builds, including those with no ZIP. Artifact checks remain a separate release requirement.

Go tests, Node.js tests and Site unit tests report automatically. A Shell, Python or Node.js script can write a [JUnit XML report](backend/api/README.md#task-test-results) to `$DEVOPS_JUNIT`. A failed case, an error or an invalid explicit report fails that task even when the script exits successfully.

### Coverage gates

Double-click a test or script task, enable **Check coverage** and enter a whole percentage from 0 to 100. Even 0 requires a valid report. Go tests measure statements, Node.js tests and Site unit tests measure lines. Scripts can write Go, LCOV, Cobertura or JaCoCo data to `$DEVOPS_COVERAGE`. [See the supported formats and limits](backend/api/README.md#task-coverage-gates).

Open **Quality reports → Coverage** to compare each task with the threshold saved for that build. Missing or invalid data and insufficient coverage fail the task. If a report is missing, search for the build number and open its log. A passing coverage gate cannot override a failed test or command.

## Production CD workflow

For a production Kubernetes stage, choose **Rolling update** for one Deployment, **Canary** for two Deployments behind one Service, or [**Helm upgrade**](backend/api/README.md#helm-upgrades) for an existing release with one Deployment and one Service. An internal build needs a passing artifact check and a registered image. An external image needs a valid permit. Both paths pin an OCI digest and require a reviewer other than the requester.

Choose [environment approvals](backend/api/README.md#environment-approvals) for each CD stage. You can also require [several levels of review](backend/api/README.md#sequential-approvals). For example, one tester must approve before both service owners can sign off. A rejection at the current level closes the request immediately.

Publishers can set an [approval deadline](backend/api/README.md#approval-deadlines-and-withdrawal), a [deployment window](backend/api/README.md#deployment-windows), or both. Reviewers may approve early. The operator must download the staging artifact or claim the production release during the window. Deployments still start manually. To correct a pending request, go to **Approvals → Requests**, withdraw it with a reason and submit a new request. The history retains both records.

```mermaid
sequenceDiagram
    participant P as Publisher
    participant A as DevOps API
    participant R as Reviewer
    participant D as Operator host
    participant K as Kubernetes
    P->>A: Submit target, strategy and OCI digest
    break Rejected, withdrawn or expired before final approval
        A-->>P: Close request and retain history
    end
    loop One approval level at a time
        R->>A: Confirm the strategy and approve
        A-->>R: Return pending or approved
    end
    D->>A: Validate target and claim approved request
    alt Rolling update
        D->>K: Update the image on one Deployment
    else Helm upgrade
        D->>K: Check chart, values and revision, then upgrade
    else Canary
        D->>K: Start and observe the canary
        opt Canary passes
            D->>K: Promote, verify and scale down canary
        end
    end
    K-->>D: Pod readiness and service endpoints
    opt Verification fails
        D->>K: Attempt rollback and verify
    end
    D->>A: Report outcome
```

Match the [operator configuration](backend/api/README.md#production-rollout-strategy) to the approved strategy. The driver checks Pod readiness and service endpoints and attempts to restore the previous version if verification fails. After an interruption, retry the same command as the original publisher to reconcile live state and saved receipts. See [production rollouts and rollback](docs/production.zh-CN.md).

For staging, the `stack` driver updates DevOps on the local Docker Desktop cluster. The `site` driver can publish to a single VM through Ansible. Other site targets require a trusted adapter.

### Coordinate multiple services

In **Releases → CD pipelines**, use the **Access** column to [limit editing and requesting releases separately](backend/api/README.md#cd-access). These lists cover one named CD pipeline. Use environment publishers to protect a target across pipelines.

In **Releases → Release plans**, submit [one plan](backend/api/README.md#multi-service-release-plans) for 2–20 services in a project. Use a different CD pipeline and environment for each. Each service requires its own approval. Operators start deployments manually and report the outcome of each service. For example, a portal rollout can wait for both API and worker deployments.

```mermaid
flowchart LR
    A[Approve every request] --> B[Deploy API]
    A --> C[Deploy worker]
    B --> D{Both deployments still successful?}
    C --> D
    D -->|Yes| E[Deploy portal]
    D -->|No| F[Stop and inspect receipts]
```

## Quick start

The steps below target Docker Desktop. For a separate cluster, follow the [HTTPS gateway and external PostgreSQL installation guide](docs/cluster.zh-CN.md).

### Start the console

Use a single-node Docker Desktop Kubernetes cluster with context `docker-desktop`, node `desktop-control-plane`, native sidecar support, a default StorageClass and the local Docker engine. Install Git, Bash, Make, OpenSSL, Python 3.10+, Go as specified in [go.mod](backend/go.mod), Node.js 24, pnpm 11 and kubectl with Kustomize. The local driver requires macOS or Linux.

```sh
git clone https://github.com/eason2865/devops.git
cd devops
make verify contract guards manifests
make up
make status
make forward
```

Leave the port forward running and open [the console](http://127.0.0.1:18180). A fresh installation has no projects. Sign in using the contents of the token files under `.local/k8s/secrets/`.

| Console name | Token file | Suggested setup for the first project |
| --- | --- | --- |
| `admin` | `admin` | Create the project and select `ops01` as its first maintainer |
| `ops01` | `maintainer` | Add the two members below and assign their roles |
| `dev01` | `developer` | Developer and publisher |
| `qa01` | `tester` | Tester and approver |

The built-in administrator has full access to every project. Other accounts need project membership. Nobody can approve their own release. Designated reviewers and [environment publishers](backend/api/README.md#environment-publishers) must also be active project members on the corresponding list, including administrators. Each environment can limit who requests a release and who deploys it. The project roles determine which actions each listed member can take.

### Run your first pipeline

In a second terminal at the repository root, bind the current Git HEAD. Replace `1` with your project ID. Bind only trusted repositories and rebind after a commit.

```sh
python3 scripts/runner.py bind 1 stack
```

1. As `dev01`, open **Pipelines → CI pipelines** and run the default Kubernetes CI pipeline. Expand a build under **Runs** and select a task to inspect its saved configuration and effective parameters. Open logs from the row or a task’s log icon. The console shows the last 16 KiB by default. When available, extended logs contain up to 128 KiB per task.
2. As `qa01`, open **Pipelines → Quality reports** to verify the ZIP digest, archive structure and HTML.
3. As `dev01`, request a staging release for that build. As `qa01`, review the request. The latest check for the artifact must pass at request, approval, staging download and successful deployment reporting.

**For a checks-only workflow**, create a named **Custom · Archive CI** pipeline, add a **File check** for `README.md`, save and run. Download the ZIP to inspect the JSON receipt in `artifact.bin`. A build or test script can also produce a single file of up to 1 MiB.

### Deploy this repository locally

Keep the port forward running. Open the account menu at the bottom of the sidebar and choose **Personal access tokens**. Create a publisher's PAT, store it in a private file and set `PUBLISHER_TOKEN_FILE` to its path. Replace the two numbers with your project ID and the approved request’s `release_id`. Each service has its own ID, even in a multi-service plan.

```sh
python3 scripts/deliver.py 1 1 < "$PUBLISHER_TOKEN_FILE"
```

For rollback, retain the previous images and the operator's receipts. Run the following command as the same publisher. It restores workloads only. Database migrations require separate handling.

```sh
python3 scripts/deliver.py 1 1 --rollback < "$PUBLISHER_TOKEN_FILE"
```

Select a sidebar group name to open its first available page. The arrow expands or collapses the group without leaving the current page. When upgrading from an older web version, reload open tabs once after saving drafts.

## Guides

| Task | Documentation |
| --- | --- |
| Connect a project | [Git repositories and GitHub push triggers](docs/git.zh-CN.md) · [Project variables](docs/variables.zh-CN.md) · [Pipeline configuration](docs/pipeline.zh-CN.md) |
| Build and release | [Job troubleshooting](docs/jobs.zh-CN.md) · [Kubernetes operations](docs/operations.zh-CN.md) · [Production canaries and VM staging](docs/production.zh-CN.md) |
| Integrate external tools | [OIDC and OCI registries](docs/integrations.zh-CN.md) · [Jenkins, Redis, S3, BuildKit, Harbor and Grafana](docs/tools.zh-CN.md) · [OpenAPI and MCP](backend/api/README.md) |

Edit a project in **Projects** to rename it or pause new builds and reruns. Existing builds continue. Register clusters and VMs under **Resources**, then configure environments under **Releases**. Importing Kubeconfig saves only the context name by default. You can encrypt selected credentials in the browser. Back up the operator key `.local/k8s/secrets/deployment.pem` separately from the database.

**Service health** shows workloads in authorized namespaces. Node counts reflect observed Pods. The optional Grafana link in **Overview** carries the project and time range. The bell opens the searchable message center with read tracking and rich-text announcements.

Administrators can create users and rotate sign-in credentials. Resetting a credential revokes the user's active sessions and personal tokens. New accounts require a project role before accessing project data.

## Release and upgrades

Use an annotated tag for a reproducible source version. Release 1.20.0 requires migrations 001–057. Drain builds and apply the migrations and grants before upgrading the Worker and Job image. Production targets require Kubernetes. Reconfigure incompatible CD pipelines before resuming releases. Stop older API replicas, Workers and Git receivers before enabling CD edit or request lists, CI edit or run lists, multi-service plans, publisher restrictions or deployment windows. Keep the API, console and operator scripts compatible with migration 057. Older APIs can serve restricted downloads.

Pause repository syncs and production releases during the upgrade. Update the console, all API replicas, worker, build Job toolchain, optional Git connector and production drivers together. Back up each operator’s production claim journal. Before upgrading, [rehearse a database restore](docs/operations.zh-CN.md#验证备份) and review the [migration notes](docs/migrations.zh-CN.md). On Docker Desktop, [back up delivery data](docs/operations.zh-CN.md#同时备份交付文件) with `python3 scripts/backup.py --include-delivery`. Back up secrets, images and external storage separately.

This is a single-node installation. A public ingress, a hosted identity provider, highly available database and remote build isolation are outside this deployment. See [Security](SECURITY.md) before use.

[Contributing](CONTRIBUTING.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Apache License 2.0](LICENSE)
