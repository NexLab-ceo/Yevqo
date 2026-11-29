# Control Plane HTTP and Agent API

This page inventories route groups registered by the Go Control Plane. It complements [Yevqo Pro REST API](api.md), which documents the versioned /v1 API and API-key authentication.

This is not a generated OpenAPI contract. Exact methods, JSON fields, validation and response shapes are defined by the handler in internal/control. Check the handler before building an integration.

## Base URL and transports

- Dashboard/API origin: the Control Plane HTTP(S) origin.
- Agent WebSocket: /ws.
- Browser log stream: /ws/logs.
- GitHub webhook receiver: /webhooks/github/...
- Cloudflare OAuth callback: /oauth/cloudflare/callback.

Use HTTPS/WSS for public endpoints. The Agent URL must include /ws.

## Authentication classes

| Class | Authentication |
|---|---|
| Public account routes | No session; registration can be disabled |
| Session routes | Control Plane session cookie |
| Admin routes | Session plus platform Owner/Admin/Auditor authorization |
| Agent WebSocket | Device/account Agent credential protocol |
| Provider callbacks | Provider state or signature validation |
| Agent update downloads | Public read-only metadata/artifact endpoint |

The route's presence does not imply public access. Middleware is attached in registerRoutes; check both middleware and handler before exposing routes through a proxy.

## Public and account routes

| Route | Purpose |
|---|---|
| POST /api/register | Account registration |
| POST /api/login | Create browser session |
| POST /api/logout | End browser session |
| GET /api/public-config | Public UI/registration configuration |
| GET /api/subscriptions | Public plan catalog |
| POST /api/subscriptions/webhook | Billing provider callback |
| POST /api/device-pairing/claim | Consume one-time device pairing code |
| GET /oauth/cloudflare/callback | OAuth callback with state validation |

## Authenticated account and workspace routes

| Route group | Purpose |
|---|---|
| /api/me and /api/password | Account details and password change |
| /api/agent-token and /api/device-pairing | Agent credential and pairing management |
| /api/api-keys | REST API key lifecycle |
| /api/workspaces | Workspace operations |
| /api/workspace/members | Membership and workspace roles |
| /api/workspace/invitations | Workspace invitations |
| /api/settings | User settings |
| /api/notifications | Notifications |
| /api/audit-logs | Workspace audit history |
| /api/reports | Reports |

## Devices, applications and projects

| Route group | Purpose |
|---|---|
| /api/devices | Device inventory and device-scoped operations |
| /api/sites | Applications/sites and site-scoped operations |
| /api/projects | Project inventory and lifecycle |
| /api/projects/{id}/environments | Project environments and assignments |
| /api/projects/{id}/members | Project role overrides |
| /api/projects/{id}/repository | Verified GitHub App repository binding |
| /api/projects/{id}/deployments | Deployment targets and runs |
| /api/deployments | Deployment inventory |
| /api/templates | Application templates |
| /api/monitoring | Monitoring and telemetry |
| /api/logs | Operational logs |

Site routes are nested under /api/sites/{device_id}/{site_id}. Device and site IDs must belong to the authenticated workspace. Project-scoped requests must also pass project-role authorization.

## Integrations and networking

| Route | Purpose |
|---|---|
| /api/integrations | Connect/list integrations |
| /api/integrations/{id} | Integration detail/disconnect |
| /api/integrations/{id}/repositories | Accessible repository list |
| /api/integrations/github-app/config | GitHub App configuration |
| /api/integrations/github-app/state | One-time GitHub App install state |
| /webhooks/github/... | Signed GitHub webhook receiver |
| /api/cloudflare | Cloudflare account configuration |
| /api/cloudflare/zones | Zone discovery |
| /api/cloudflare/tunnel-create | Create Tunnel through selected Agent |
| /api/cloudflare/tunnel-routes | Tunnel route management |
| /api/cloudflare/dns | DNS operations |
| /api/cloudflare/oauth/start | Start OAuth |
| /api/cloudflare/oauth/zones | OAuth-authorized zone discovery |
| /api/cloudflare/oauth/select-zone | Select zone |

GitHub webhooks use per-target HMAC validation, replay protection, branch filtering and exact commit checkout. Cloudflare API/OAuth credentials and Tunnel connector tokens are separate credentials.

## Databases, backups and schedules

| Route group | Purpose |
|---|---|
| /api/databases/servers | Database server inventory and lifecycle |
| /api/databases | Database instance operations |
| /api/databases/{id}/test | Connection test |
| /api/databases/{id}/stats | Statistics |
| /api/database-connections | Application database connections |
| /api/backups | Backup inventory and creation |
| /api/backups/{id}/transfer | Backup transfer |
| /api/backups/{id}/... | Backup chunk operations |
| /api/backups/restore | Database restore |
| /api/backups/restore-site | Site restore |
| /api/backup-schedules | Backup schedules |
| /api/scheduled-tasks | Application scheduled tasks |

A queued Agent command is not proof of completion. Confirm the Agent result and persisted backup/restore state.

## Platform administration

| Route | Purpose |
|---|---|
| /admin/api/users | User management |
| /admin/api/users/export.csv | CSV export |
| /admin/api/stats | Platform summary |
| /admin/api/health | Health diagnostics |
| /admin/api/audit | Platform admin audit |
| /admin/api/platform-admins | Platform roles |
| /admin/api/settings/platform | Platform settings/provider credentials |
| /admin/api/subscriptions | Subscription administration |
| /admin/api/packages/agent | Publish standalone Agent package |
| /admin/api/backups/control-plane | Control Plane database backup |
| /api/system-logs and /logs/system | Admin-only system logs |
| /updates/agent/... | Public read-only Agent update channel |

Auditor is read-only. Only the platform Owner can grant or revoke platform administrator roles.

## Agent WebSocket protocol

GET /ws is the persistent Agent connection. It carries authenticated heartbeats, telemetry, typed commands, command results and operational events. GET /ws/logs is the authenticated browser log stream.

The protocol envelope and payload schemas are defined in internal/shared. Command dispatch is in internal/agent/commands.go. Use those types as the schema source of truth; do not invent command names or payload properties.

## Errors and request tracing

The HTTP middleware returns X-Request-ID and records request outcomes in the administrator system log. Use that ID to correlate the browser request, Control Plane log and Agent event. A successful HTTP response may only mean a command was queued; device-side completion must be confirmed by the Agent result.

Never share session cookies, API keys, pairing tokens, OAuth credentials, private keys or database passwords in diagnostic reports.
