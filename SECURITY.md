# Security

Fixes target the main branch. The default installer is for an isolated, trusted local Kubernetes cluster. Keep the gateway on loopback. The [separate cluster profile](docs/cluster.zh-CN.md) requires a TLS gateway and verified database TLS. Its internal HTTP traffic assumes a trusted network with enforced NetworkPolicies. Keep the API and Worker private.

- Protect the entire `.local` directory, Kubernetes Secrets, cluster credentials, tokens, cookies, artifacts, logs and database backups.
- Keep the deployment private key on the trusted operator host. Back it up separately. Verify the API endpoint and CA digest independently before enabling encrypted imports. Use dedicated least-privilege credentials for each environment.
- Bind only reviewed Git commits. Build commands run in Kubernetes Jobs. The operator workstation assembles images from approved build outputs and applies deployments. Keep the Worker credential separate from user credentials and keep Docker access off build Pods. Keep untrusted repositories off this machine.
- Separate build, review and publishing privileges. Use short-lived personal tokens and revoke obsolete tokens. The approving user must differ from the applicant.
- Restrict access to Kubernetes exec, Secret reads and workload changes. These operator privileges sit outside application RBAC.

## Reporting a vulnerability

Use **Security → Report a vulnerability** on [GitHub](https://github.com/eason2865/devops/security) when available. If that option is unavailable, open an issue titled “Private security contact requested” without technical details and wait for a private channel. Do not include a proof of concept, affected credentials or sensitive data in a public issue.

Privately share the affected revision, setup mode, minimum reproduction with synthetic data and expected impact. Please coordinate disclosure with the maintainer.
