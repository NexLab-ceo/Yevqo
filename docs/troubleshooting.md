# Yevqo troubleshooting handbook

Use the exact error text and diagnostic/request ID. Do not infer the root cause from an HTTP status alone.

## 1. Agent or service does not start

1. Check the correct service name for the installed package:
   - All-in-one: `yevqo-agent`
   - Standalone Agent: `yevqo`
   - Control Plane: `yevqo-control`
2. Inspect `sv status <service>` and the service log.
3. Confirm the binary exists under `$PREFIX/bin`, the config exists in Termux private storage, and the configured data root is accessible.
4. Check Android battery/background restrictions and whether Termux was force-stopped.
5. Do not create a second service directory or copy a config over an existing one without understanding which package owns it.

## 2. `fork/exec ... permission denied` / `EACCES`

Android/Termux may reject direct execution of a package script or binary in a background service context even when it works in an interactive shell. The exact failing executable matters.

### Termux `pkg`

For the Cloudflare install path, current Agent code first tries to execute Termux's `pkg` command normally. If the operating system returns `EACCES`, it retries by invoking the `pkg` script explicitly with Termux Bash. This is important because the current Termux `pkg` implementation uses Bash arrays, `[[ ... ]]`, process substitution and Bash parameter expansion; Android's `/system/bin/sh` is not a compatible interpreter. The package operation remains timeout-bounded. This fallback is limited to permission-denied errors; other package-manager failures are returned. The one-command standalone installer and legacy source installers also retry Termux pkg through Bash only when the shell reports exit status 126.

The Agent also applies the same EACCES-only fallback when starting the installed cloudflared connector. If connector startup fails, its temporary token file is removed. After installing an Agent build containing these fixes, retry **Install cloudflared**. If it still fails, capture:
- The complete error after the operation.
- The diagnostic ID and HTTP status.
- Whether `pkg install cloudflared -y` works from the interactive Termux prompt.
- Whether `$PREFIX/bin/bash` exists and can run the Termux `pkg` script.

Do not use `chmod 777`, root-only workarounds, or download a random Linux binary. A fallback attempt is not proof that the package installed.

### Git

Git deployment subprocesses use the Termux shell with positional arguments and retry through the Android system shell when the Termux shell launch returns `EACCES`. Confirm that Git is installed and that the Agent service has the same Termux environment and permissions as the interactive session.

### PHP / Node / custom runtime

The Agent runtime launcher has an Android shell fallback for direct process-start `EACCES`. The same bounded fallback is used by database initialization/lifecycle, PostgreSQL and MariaDB queries/backups/restores, scheduled tasks, build commands, device diagnostics and optional Tailscale checks. Control Plane-side MariaDB bootstrap, streamed database backup and Debian package metadata/version inspection use the matching fallback. Confirm each runtime/tool is installed in the same Termux prefix and available in the service PATH. A successful fallback process start does not prove the application became healthy; check its logs and HTTP health check.

## 3. Cloudflare Tunnel installation or creation returns HTTP 400/502

A failed Agent-side install or connector start is returned as HTTP 502 (the upstream device operation failed); validation/precondition errors can still be HTTP 400. The Agent's command error is the useful cause.

1. Open Admin → Logs/System and filter Cloudflare/Agent errors around the request time.
2. Search by the diagnostic/request ID returned by the UI.
3. If the message contains `fork/exec .../pkg: permission denied`, follow the Termux `pkg` section above and update the Agent first.
4. If the package installs but `cloudflared` is not found, verify the Termux package and PATH in the Agent service environment.
5. If installation succeeds but Tunnel creation fails, separate the stages: Tunnel token validity, connector startup, edge connection, ingress configuration, DNS record and local origin health. If Agent reports that a Tunnel is already running outside its current process state, an old detached connector survived an Agent restart; stop the existing Tunnel before creating another.

Never paste a Cloudflare API token, OAuth secret, refresh token or Tunnel token into chat or logs.

## 4. Cloudflare hostname returns 530 / 502 / 404

These statuses do not all mean the Tunnel is broken.

- **530:** inspect Cloudflare edge/origin configuration and the hostname's DNS target.
- **502:** the connector may be connected while the local origin is stopped, listening on the wrong port, or refusing connections.
- **404:** the hostname may have no matching ingress rule, or the origin application may return 404.

Verify each layer independently:
1. Local origin responds at `http://127.0.0.1:<port>`.
2. The Tunnel connector is running and connected.
3. The hostname resolves to the expected Cloudflare target.
4. The ingress maps the exact hostname to the correct local origin.
5. Test the public hostname from outside the device's local network.

A connected Tunnel does not prove that the origin is healthy. See [Cloudflare Tunnel](cloudflare-tunnel.md).

## 5. WebSocket disconnects / close 1006

Close code 1006 is an abnormal disconnect, not a diagnosis. Check:
- The configured Agent URL uses `ws://` for trusted local HTTP or `wss://` for HTTPS and ends in `/ws`.
- The Control Plane is reachable and the reverse proxy permits WebSocket upgrades.
- The Agent token belongs to the device and has not been revoked.
- The Android network has not changed and Termux remains alive.
- Control Plane and Agent logs share the same approximate timestamp/request ID.

## 6. Git checkout or clone fails

- Confirm the repository URL is HTTPS or SSH and contains no embedded credentials.
- Confirm Git exists in the Agent's Termux PATH.
- For private repositories, verify the configured GitHub App/PAT has access to that repository.
- Inspect the full Agent error; distinguish DNS/network errors, authentication errors, Git safe-directory errors and OS-level EACCES.
- Do not disable Git's ownership protection globally. Yevqo marks only its generated staging repository as safe.

## 7. Migration or database startup errors

- Check MariaDB is running and the configured DSN points to the expected local database.
- Check that the migration directory contains the packaged SQL files.
- If a migration checksum mismatch appears, the applied migration file has changed relative to the stored database hash. Restore the exact canonical file; never edit or delete the applied migration history to silence the error.
- If a new additive migration fails partway, inspect the first failing SQL statement and the actual database schema before retrying. MySQL DDL can commit implicitly.
- Do not delete the database or `schema_migrations` as a generic repair.

## 8. UI loads but API returns 404/500

- Confirm the Control Plane binary and static UI belong to the same package version.
- Check that the configured `static_dir` contains `index.html` and `_app/`.
- For 500 errors, use the request ID and Admin system log to locate the underlying database/Agent/provider error.
- A frontend route existing does not prove its API endpoint or feature is operational.

## 9. Pairing fails

- Generate a fresh pairing code/token from the intended signed-in account.
- Pairing codes are short-lived and single-use; do not reuse an expired or consumed code.
- Confirm the Agent URL points to the correct Control Plane and includes `/ws`.
- Do not copy a device-scoped token from another account/device.
- Check whether the device is already registered under another user before attempting to reuse an old device ID.

## 10. Safe diagnostic report

Include:
- Yevqo package and Agent versions.
- Android version and Termux source.
- Operation name, HTTP status and diagnostic/request ID.
- Exact non-secret error text and approximate time.
- Whether the same command works interactively in Termux.

Redact cookies, pairing tokens, API keys, PEM/private keys, database passwords, OAuth credentials and Tunnel tokens. Never upload the full Agent config file.
