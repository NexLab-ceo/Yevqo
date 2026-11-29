# Yevqo managed database guide

Yevqo database services are installed and operated by the Agent on the selected Android/Termux device. The Control Plane stores metadata and sends typed operations; it does not host user databases in a remote cloud service.

## Supported engines and placement

The current Agent has typed workflows for PostgreSQL and MariaDB/MySQL. On Android/Termux:
- Packages are installed from the native Termux repository.
- PostgreSQL/MariaDB data directories are stored under the Agent's Termux private prefix.
- Managed servers bind to loopback; do not expose database ports through public DNS or a Tunnel.
- Each managed server has its own data directory and server record.
- Installing a database server requires an online Agent and a confirmed install result.

A saved server configuration is not the same as a successful installation. The UI should show planned/installing/ready/failed state based on Agent results.

## Install a server

1. Open Databases → Database Servers.
2. Select the target online Android device and engine.
3. Review port, data directory, resource settings and TLS options.
4. Start installation and wait for Agent confirmation.
5. Confirm the server reaches Ready and run the connection test.

The Agent refuses to initialize an unexpected non-empty data directory or overwrite a detected existing database cluster. Use the existing-server workflow for data that is already present; do not point a fresh installer at a production directory.

## Database and application user lifecycle

After a server is Ready:
1. Create a database with a valid engine-specific name.
2. Create a dedicated application user with a strong password.
3. Grant only the required database/schema privileges.
4. Test the connection from the Agent.
5. Attach the database to the correct project/environment and site.

Do not reuse the database server's administrative account in application runtime configuration. Keep application credentials separate per database/site/environment.

PostgreSQL and MariaDB role/privilege operations validate names and allowed privilege sets before executing SQL. Do not attempt to grant global superuser privileges to an application user.

## Project and environment scope

Project/environment assignment is application-level authorization and organization. A database assigned to an environment can be selected only by sites in the same project/environment under the current API checks. Detaching a resource does not delete the underlying database or its files.

This is not OS/container isolation. A workload running under the same Termux app identity may still access files permitted to that app.

## TLS and network access

Managed database listeners are intended to bind to 127.0.0.1. TLS settings are configured per managed server. Use the Agent connection test after changing credentials or SSL mode.

Do not create a public Cloudflare hostname for PostgreSQL/MySQL ports. If remote administration is required, use a separately secured private network path and keep the database listener private.

## Backups and restore

- PostgreSQL backups use the PostgreSQL custom archive format and are verified with pg_restore listing before being marked verified.
- MariaDB/MySQL backups use SQL dump files and are stored in Termux private storage.
- Site backups and database backups have different restore paths and status semantics.
- Cross-device backup transfer verifies the received size and archive format before finalizing.
- Managed database restore creates a new database target rather than overwriting an existing database in the normal restore workflow.
- Retention schedules are scoped to a site/database resource and must be monitored for Agent connectivity and completion.

A backup is not verified until the Agent completes its integrity check. Test restore using disposable data before relying on backups for production recovery.

## Failure handling

- If the Agent is offline, server/database operations cannot complete.
- If package installation fails, inspect the exact Termux pkg error and Agent diagnostic ID.
- If the server is not Ready, do not issue database creation/restore commands.
- If a database directory is non-empty, stop and inspect it; do not delete files to force installation.
- If a backup is incomplete or unverified, do not transfer or restore it.
- After an Agent restart, confirm the database server process is still alive and its status reconciles with the Control Plane.

See [Troubleshooting](troubleshooting.md) for Termux EACCES, package, process and connectivity diagnostics.
