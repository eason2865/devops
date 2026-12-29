# Contributing

English and Chinese issues and pull requests are welcome. For security concerns, follow [SECURITY.md](SECURITY.md).

1. Fork the repository and branch from main. For a change affecting permissions, persistent data or the execution model, explain the use case in an issue first.
2. Keep the change focused. Document any schema change, upgrade path and rollback behavior. Example credentials and projects must be synthetic.
3. Run `gofmt` on edited Go files and `./local.sh verify` from the root. The [README](README.md) lists prerequisites. The full check uses Docker, Chrome and local ports 5173 and 8080. A standalone `go test ./...` skips PostgreSQL tests without TEST_DATABASE_URL.
4. For deployment changes, use a fresh, dedicated Docker environment. Run `./scripts/stack.sh up`, `node checks/console.cjs` and `python3 checks/staging.py` after the main check. The staging check stops the worker, creates a project, publishes a site and exercises rollback. It expects a baseline different from the built-in sample. Do not run it against a shared stack.
5. Submit the PR with the behavior change, reproducible test results and any known limitations. Never attach the contents of .local or raw authentication traffic.

Use a short descriptive commit subject such as `fix: reject revoked build retries`. Contributions are made under the [Apache License 2.0](LICENSE). Follow the [code of conduct](CODE_OF_CONDUCT.md).
