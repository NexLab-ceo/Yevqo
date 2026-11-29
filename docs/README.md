# Yevqo documentation

This directory contains the operational, architectural, API, security and development documentation for the current `main` branch.

## Public documentation

The public, version-independent user documentation and installer are hosted at [yevqo.cc.cd/docs](https://yevqo.cc.cd/docs/). The one-command Android Agent installer is [https://yevqo.cc.cd/install.sh](https://yevqo.cc.cd/install.sh). Do not use a raw URL from this private-capable source repository in user-facing pairing commands.

## Start here

| If you need to… | Read |
|---|---|
| Understand what runs on the owner's phone and what runs on user devices | [Architecture](architecture.md) |
| Install and operate Control Plane or Agent on Android/Termux | [Operations guide](operations.md) |
| Diagnose startup, Git, PHP, package, Cloudflare and WebSocket failures | [Troubleshooting](troubleshooting.md) |
| Understand accounts, tokens, secrets, roles and isolation boundaries | [Security model](security.md) |
| Integrate with the Control Plane HTTP API or Agent WebSocket | [Control Plane API reference](control-plane-api.md) |
| Use the versioned Pro API and API keys | [Yevqo Pro REST API](api.md) |
| Build, test, package and contribute to the repository | [Development guide](development.md) |

## Feature guides

- [Platform administration](admin-guide.md)
- [Managed databases](database-guide.md)
- [Build Engine, yevqo.yml and deployment](build-engine.md)
- [Project workspaces and environments](project-workspaces.md)
- [GitHub App and automatic deployments](github-app.md)
- [Cloudflare Tunnel and public routing](cloudflare-tunnel.md)
- [Package updates](updates.md)
- [Command-line client](cli.md)
- [First installation smoke test](first-test.md)
- [Dokploy parity roadmap and implementation notes](roadmap-dokploy-parity.md)

## Source of truth and status

- The root [README](../README.md) is the product and package overview.
- The root [codex.md](../codex.md) contains repository rules and the current implementation/status ledger.
- Source code, tests, SQL migrations and CI workflows are authoritative when they differ from older explanatory text.
- A feature described here as implemented is not necessarily verified on every Android device. Physical Android/Termux verification is called out separately.

## Scope

Yevqo is Android/Termux-first. The central Control Plane is operated by the platform owner on their Android device. Users connect their own Android/Termux Agents; workloads execute on those connected devices. Yevqo does not supply user compute or promise Linux VPS/container execution.
