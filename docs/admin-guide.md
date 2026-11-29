# Yevqo platform administration

This guide is for the platform owner and delegated platform administrators. Platform administration is separate from workspace membership and project roles.

## Platform roles

| Role | Capabilities |
|---|---|
| Owner | Full platform administration; grant/revoke platform roles; protected primary owner identity |
| Admin | Manage users, platform settings, packages, operational health and audit data |
| Auditor | Read-only access to the platform admin surface |

The configured primary AdminUsername is seeded as platform Owner at startup/first successful login. Only Owner can grant or revoke platform administrator roles. The primary Owner cannot be removed, demoted or blocked. Backend middleware enforces read-only Auditor access; hiding a button in the UI is not the security boundary.

## Admin areas

### Users

Admin → Users supports server-side search and pagination, account status/plan filtering and CSV export. Account plan changes are administrative operations; they are not an automated payment entitlement flow. Before changing account state, review its devices and workspace-owned resources.

### Access

Admin → Access lists platform administrators and roles. Use it to grant Admin or Auditor access to an existing account and revoke delegated platform access. Do not share platform administrator accounts.

### Platform settings and integrations

Admin → Platform Settings stores platform-level provider configuration. GitHub App and Cloudflare OAuth client credentials are server-side secrets. The UI should display connection/configuration state, not return stored private keys or OAuth secrets in plaintext.

After changing a provider secret:
1. Save the new value.
2. Run the provider's connection/verification flow.
3. Confirm repository/zone discovery succeeds.
4. Review the system log for provider errors.
5. Rotate/revoke the old credential at the provider after the new credential works.

### Agent packages

Admin → Agent Packages publishes the standalone ARM64 Agent package.

1. Upload the .deb and matching SHA256SUMS file together.
2. Control Plane verifies Package=yevqo, Architecture=aarch64, Debian version syntax and that the checksum manifest contains the exact versioned filename.
3. It computes the uploaded file's SHA-256 and compares it with the supplied manifest.
4. Only a strictly newer immutable package version can replace the active latest.json manifest.
5. The public Agent update channel exposes latest.json, SHA256SUMS and the versioned .deb read-only.

Do not upload Yevqo All to this endpoint. The standalone updater consumes this Agent-only channel. See [Package updates](updates.md).

### System, logs and backups

- Admin → System displays Control Plane DB ping, uptime, process memory/goroutines, connected Agent count and DataRoot storage.
- Admin → Logs/System shows operational events and request diagnostics.
- Admin → Audit records platform administrator changes and outcomes.
- Admin → Operations exposes Control Plane database backup operations.

A health indicator is a point-in-time check, not an uptime guarantee. Verify that a backup artifact exists and can be restored; do not treat a successful API response alone as restore verification.

## Operational safety

- Back up the Control Plane database, data root and private config before changing package versions or database settings.
- Do not edit SQL migration files already applied to a live database.
- Do not paste API keys, OAuth client secrets, private keys, Cloudflare tokens, database passwords or session cookies into Admin notes or logs.
- Do not use platform Admin access to bypass workspace/project authorization.
- Review Admin audit records after sensitive actions.
