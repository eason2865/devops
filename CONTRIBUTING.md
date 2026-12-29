# Contributing

Keep changes focused on the CI/CD product. Describe the user-visible behavior, permissions, migration impact and rollback path. Keep both console languages in sync. Update the HTTP contract when handlers change.

Run `make verify contract guards manifests` and `pnpm --dir frontend build` with the versions in the README. Verify the affected workflow locally, including denied access and retries. Summarize the results in the pull request. Keep test harnesses, fixtures, demonstration projects, screenshots, credentials, local environments and generated archives out of the public tree. Inspect the staged diff before committing.

Build the backend once with `make backend-image TAG=local-001` using a fresh local tag. The `devops-backend` image runs `/devops server` in the API Deployment and `/devops worker` in the Worker Deployment. Each role has its own database credentials. Check both startup paths when changing the shared executable. The frontend and Kubernetes Job toolchain have separate `frontend-image` and `job-image` targets.

The Kubernetes installer and release operator use trusted local resources. Do not run proposed changes from an untrusted pull request on a workstation with cluster credentials. Read [SECURITY.md](SECURITY.md) for private reporting.

## Releases

Keep development on `main`. Commit each reviewed change and use annotated `vMAJOR.MINOR.PATCH` tags for verified releases. Match the OpenAPI version to the release. Verify the console, Worker, migrations and delivery flow before tagging. Never move a published tag.
