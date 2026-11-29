# Yevqo security model

This document describes the security boundaries visible in the current implementation. It is not a claim of independent security certification or a substitute for deployment-specific review.

## 1. Trust boundaries

Yevqo has four principal boundaries:

1. **Browser → Control Plane:** authenticated account/session requests and browser-originated mutations.
2. **Control Plane → Agent:** authenticated outbound Agent WebSocket connections and typed command/result messages.
3. **Control Plane → providers:** GitHub and Cloudflare OAuth/API calls using server-side credentials.
4. **Agent → device/workload:** the Agent runs approved operations and user-supplied project code inside the Termux app environment.

The Control Plane is multi-user and centrally operated by the platform owner. Every resource read or mutation must be authorized on the server against the owning account/workspace/project/device. Frontend hiding is not authorization.

## 2. Authentication and sessions

- Account passwords are hashed with bcrypt.
- Registration and password changes use a 12–72 byte policy; leading/trailing whitespace is rejected to avoid ambiguous passwords.
- Browser sessions are random 256-bit identifiers stored server-side and expire after 30 days.
- The session cookie is HttpOnly and SameSite=Lax. Secure is enabled according to the Control Plane HTTPS configuration.
- Logout and account status changes must invalidate server-side sessions.
- Do not expose session cookie values in URLs, logs, screenshots or shell history.

The cookie name retains a legacy internal identifier for compatibility; that does not change the Yevqo product name.

## 3. Agent pairing and device credentials

- New pairing codes are short-lived and single-use.
- Pairing codes and device Agent credentials are stored as SHA-256 hashes in the Control Plane database.
- A claimed device receives a credential scoped to that device identity; legacy account-wide tokens remain supported for compatibility.
- Device ownership is checked when reconnecting. A device UUID cannot be rebound to another account through an ordinary reconnect.
- Revoking or replacing a device credential should be treated as terminating that device's access.

A pairing token is a secret. Do not put it in a public repository, support ticket or shared screenshot.

## 4. Secrets and configuration

- Control Plane and Agent credential-bearing configs are stored under Termux private storage, not the shared `/sdcard` data root.
- Private config files should be mode 0600 and their containing directories private.
- Integration credentials and project/environment secret values use the Control Plane's AES-GCM credential encryption paths.
- GitHub App private keys, OAuth client secrets/tokens, Cloudflare credentials and database credentials must never be returned to frontend settings APIs in plaintext.
- Logs apply sensitive-key/value and Bearer redaction, but operators should still avoid logging secrets in custom build scripts or application output.

Back up the private config securely. A data-root backup alone may not include credentials required to restore the service.

## 5. Roles and authorization

- Workspace roles govern workspace-wide resources.
- Project roles can override a member's inherited workspace role for project-scoped operations.
- Platform Owner/Admin/Auditor roles are separate from workspace roles.
- Auditor is read-only at the platform admin boundary; only Owner can grant/revoke platform roles.
- Destructive operations and provider mutations must be checked server-side.
- API keys and browser sessions have different scopes and must not be interchanged.

See [Project workspaces](project-workspaces.md) for role inheritance and resource assignment details.

## 6. Deployment and untrusted code

A deployment executes code from a repository on the selected user's Android device. This is a high-trust operation.

- Deployment and preview flows require explicit project-code consent in the Agent command payload.
- Repository URLs, branch names, site IDs, artifact paths and runtime commands are validated.
- Git subprocesses use positional arguments rather than interpolating project-controlled strings into a shell command.
- Release directories and rollback metadata are managed by the Agent.
- Build scripts can intentionally print environment variables or alter files accessible to the Termux app. Secret masking in the dashboard cannot prevent malicious code from exfiltrating a secret available to that process.

Only deploy code you trust. Do not treat a project or environment boundary as a sandbox.

## 7. Device and process isolation limitations

Current Android Agent workloads run under the Termux application identity. Project/environment assignment is application-level organization and authorization, not kernel isolation.

Yevqo does not currently guarantee:
- Separate Android/Linux users per project.
- Container isolation on the phone.
- Protection from one deployed process reading files accessible to the Termux app.
- Resource quotas enforced by a kernel cgroup.
- Continuous uptime despite Android battery, memory or force-stop behavior.

Do not host mutually hostile workloads on one Termux account.

## 8. Network and database exposure

- Managed database services are intended to bind to loopback on the Android device.
- Public access should go through an explicitly configured application route/Tunnel, not by exposing database ports.
- Use HTTPS/WSS for public Control Plane access.
- Cloudflare API credentials and Tunnel connector tokens have different privileges and should be rotated/revoked independently.
- A connected Tunnel is not proof that the application origin is healthy.

## 9. Backups and file handling

- Backup and restore paths must remain scoped to the intended resource.
- Archive extraction rejects traversal, absolute paths, links and unsupported entries in the current Agent restore flow.
- Database restore targets a new database rather than overwriting an existing one in the managed restore path.
- Keep backups private and test restore procedures; an uploaded or completed backup is not verified until its integrity/restore check succeeds.

## 10. Reporting vulnerabilities

Do not publish secrets or exploitable details in public issues. Report the affected commit/version, impact, reproduction conditions and redacted logs through a private channel available to the repository owner. Never include private keys, tokens, session cookies or full credential-bearing config files.
