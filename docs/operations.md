# Yevqo operations guide

This guide describes the supported Android + Termux operating model. Read [Architecture](architecture.md) before deploying a shared Control Plane.

## 1. Package selection

CI builds two ARM64 Debian packages. They are not interchangeable.

| Package | Intended device | Installed components | Update behavior |
|---|---|---|---|
| `yevqo-all_<version>_aarch64.deb` | Owner's phone | Control Plane, Agent binaries, web UI, migrations, setup commands and CLI | No automatic updater |
| `yevqo_<version>_aarch64.deb` | User/worker phone | Standalone Agent and setup/update commands | Optional automatic Agent updater, enabled by package post-install |

The all-in-one package exposes `yevqo-control`, `yevqo-agent`, `yevqo-cli` and setup commands. The standalone package exposes `yevqo`, `yevqo-setup` and `yevqo-update`.

The packages are built for Android ARM64 / Termux. They are not generic Debian packages for ordinary Linux distributions.

## 2. Android preparation

1. Install Termux from a trusted source and keep Termux and its packages up to date.
2. Run `termux-setup-storage` and grant the requested Android storage permission.
3. For automatic start after reboot, install Termux:Boot from the same source as Termux and open it once.
4. Allow Termux to run in the background in Android battery settings. Android may still stop long-running processes under memory or power pressure.
5. Keep private credentials in Termux's app-private prefix. Do not copy token-bearing configuration into shared storage.

Yevqo is designed for an unrooted Termux environment. Docker/Podman are not required and are not the native Android execution model.

## 3. Install and configure

Obtain the desired `.deb` from a verified Yevqo build artifact or release. The public one-command pairing installer at `https://yevqo.cc.cd/install.sh` (maintained in the separate website repository) resolves the current standalone Agent from `https://app.yevqo.cc.cd/updates/agent/latest.json` and verifies the published SHA-256, Debian package name, architecture and version before installation; it no longer pins a historical package version. For manual installation, use the exact `.deb` artifact and its matching checksum. Install it from the Termux shell using the package manager supported by the package instructions, then run the installed setup command.

For Yevqo All:
- Run `yevqo-setup`.
- Choose Control Plane, Agent, or both.
- Complete the prompts; do not overwrite an existing data root or config to resolve an installer warning.

For a standalone Agent, prefer the public one-command pairing installer: open Devices → Connect in the Dashboard and run the generated command in Termux. It fetches `https://yevqo.cc.cd/install.sh`, verifies the current Agent package against the public update manifest, consumes the one-use pairing code and writes the device credential to private Termux storage. If you install the package manually instead, run `yevqo-setup` and enter the Control Plane WebSocket URL ending in `/ws` plus the device pairing token. Keep that token private; it is a credential, not a device ID.

Use the actual versioned package filename produced by CI; do not assume a latest-download URL exists.

## 4. Runtime services

Service names depend on the package/setup command:

| Component | Service name | Control |
|---|---|---|
| All-in-one Control Plane | `yevqo-control` | `sv status yevqo-control`, `sv restart yevqo-control` |
| All-in-one Agent | `yevqo-agent` | `sv status yevqo-agent`, `sv restart yevqo-agent` |
| Standalone Agent | `yevqo` | `sv status yevqo`, `sv restart yevqo` |
| Standalone Agent updater | `yevqo-updater` | `sv status yevqo-updater`, `sv down yevqo-updater`, `sv up yevqo-updater` |

Use `sv status <service>` before restarting. A successful `sv restart` only confirms that the service supervisor accepted the operation; inspect the process and application logs to confirm readiness.

The generated Termux:Boot hook is `$HOME/.termux/boot/00-yevqo`. It starts only services whose service directories exist.

## 5. Data and configuration locations

Default paths currently used by the setup scripts:

| Data | Default path |
|---|---|
| Control Plane data root | `/sdcard/yevqo` |
| Agent data root | `/sdcard/yevqo-agent` |
| Control Plane private config | `$PREFIX/var/lib/yevqo-control/config/config.json` |
| Standalone Agent private config | `$PREFIX/var/lib/veltrix-agent/config/agent.json` |
| Control Plane application log | `/sdcard/yevqo/logs/control.log` |
| Agent logs | `<Agent data root>/logs/` |
| Termux boot log | `$HOME/.local/var/log/yevqo-boot.log` |
| Packaged UI | `$PREFIX/share/yevqo/public` |
| Packaged migrations | `$PREFIX/share/yevqo/migrations` |

The Control Plane config contains the database DSN and integration settings. The Agent config contains the server URL, device identity and credential. Treat both as secrets. Their parent directories should remain private.

Legacy config paths may be migrated by setup/startup. Do not manually move or delete configs while services are running. Take a backup first.

## 6. Database and migrations

The Control Plane uses MySQL/MariaDB. The installer prepares the database and application account; the Control Plane creates core tables and applies pending SQL migrations at startup.

- Migration files are ordered by filename.
- Applied migration names and SHA-256 hashes are recorded in `schema_migrations`.
- Migrations are append-only after release. Add a new migration; do not edit an already-applied file.
- The package migration synchronizer stages missing byte-identical files and refuses symlinks or same-name content conflicts.
- Back up the database and data root before upgrading.
- If startup reports a migration checksum mismatch, restore the canonical migration file from the matching package/repository version. Do not delete `schema_migrations` or manually mark a migration as applied.

MySQL DDL may perform implicit commits; a multi-statement migration should be written so that a partially completed retry is safe. Prefer additive, idempotent statements where possible.

## 7. Cloudflare and public access

Cloudflare is optional. The local Control Plane can be reached over a private network without a public tunnel. For public access, configure the Cloudflare OAuth/API integration and Tunnel separately.

On Android/Termux, Yevqo requests the native Termux `cloudflared` package; do not install a generic glibc Linux binary. See [Cloudflare Tunnel](cloudflare-tunnel.md) and [Troubleshooting](troubleshooting.md).

Keep these credentials distinct:
- Cloudflare API/OAuth credential: authorizes Control Plane API operations.
- Tunnel token: authenticates the Agent's `cloudflared` connector.
- Public hostname/DNS record: routes traffic to the tunnel; it does not prove that the local origin is healthy.

## 8. Logs and diagnostics

Start with service state, then inspect the component log:
- Control Plane: `/sdcard/yevqo/logs/control.log`.
- Agent: the `logs` directory under the configured Agent data root and the service log output.
- Termux boot: `$HOME/.local/var/log/yevqo-boot.log`.
- Admin → Logs/System: categorized Control Plane and forwarded Agent events, where enabled.

For an API error, record the operation, HTTP status, diagnostic/request ID, approximate time and affected device. Never include session cookies, pairing tokens, OAuth secrets, private keys, database passwords or Tunnel tokens in a report.

## 9. Backups and upgrades

Before an upgrade:
1. Confirm that the Control Plane and Agent are healthy.
2. Create and verify a database backup.
3. Back up the relevant data roots and private configuration separately.
4. Install the matching package version.
5. Allow the Control Plane to apply pending migrations.
6. Verify service status, login, device WebSocket connection, a harmless Agent command and the relevant feature.

The standalone Agent updater installs only a newer Admin-published Agent package after verifying SHA-256 and Debian metadata. Yevqo All does not auto-update. See [Package updates](updates.md).

## 10. Resource and isolation limits

Projects and environments organize resources and control access. They do not create Linux users, Android profiles, containers or separate kernels. Site processes run under the Termux app identity. Treat deployed project code as untrusted code and use explicit deployment consent.

Android may suspend Termux, revoke background time, reclaim memory or terminate processes. Yevqo cannot guarantee 24/7 uptime on a phone.
