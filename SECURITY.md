# Security

This project is under active development. Security fixes target the main branch. Both demo and Compose modes are intended for an isolated local machine with synthetic data.

- Keep the console, target and API on loopback. Demo accounts are selectable without authentication.
- Protect the entire .local directory. Do not upload access tokens, cookies, database dumps, artifacts or raw request logs.
- Use only the built-in trusted sample. A matching file digest alone does not establish the identity of a publisher.

## Reporting a vulnerability

Use **Security → Report a vulnerability** on [GitHub](https://github.com/eason2865/devops/security) when available. If that option is unavailable, open an issue titled “Private security contact requested” without technical details and wait for a private channel. Do not include a proof of concept, affected credentials or sensitive data in a public issue.

Privately share the affected revision, setup mode, minimum reproduction with synthetic data and expected impact. Please coordinate disclosure with the maintainer.
