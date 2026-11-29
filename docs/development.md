# Yevqo development guide

## Repository conventions

- Work on the existing main branch.
- Read and update root codex.md for every development task.
- Keep the Go module path veltrix for compatibility; the product/brand is Yevqo.
- Android + Termux is the primary target. Do not add Docker/Podman as a phone prerequisite.
- Preserve user data, private configs and existing database contents.
- Never edit a released/applied SQL migration; add a new zero-padded migration.
- Never commit secrets, local configs, release credentials or user data.

## Toolchain

- Go modules; module path veltrix.
- CI Go version: 1.22.
- Frontend: SvelteKit, Svelte 4 and Vite.
- CI Node version: 20.
- Android target: GOOS=android GOARCH=arm64 CGO_ENABLED=0.
- Debian package assembly: dpkg-deb.

Follow versions declared in go.mod and frontend/package.json. Avoid unrelated dependency upgrades.

## Local checks

From the repository root:

    go mod download
    go test ./...

Android ARM64 binaries:

    mkdir -p bin
    GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/yevqo-control ./cmd/control
    GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/yevqo-agent ./cmd/agent
    GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/yevqo-cli ./cmd/yevqo

Frontend:

    cd frontend
    npm install --no-audit --no-fund
    npm run build

The CI workflow verifies generated static output in public/.

Validate shell scripts and migration synchronizer:

    bash -n packaging/install-agent.sh
    bash -n packaging/setup-agent.sh
    bash -n packaging/setup-control.sh
    bash -n packaging/setup-all.sh
    sh -n packaging/postinst-all
    sh -n packaging/postinst-agent
    sh -n packaging/sync-migrations.sh
    bash scripts/test-migration-sync.sh
bash scripts/test-termux-pkg-fallback.sh

## CI and packages

- .github/workflows/Gg.yml runs on pushes to main.
- .github/workflows/build.yml is reusable and can be dispatched manually.
- CI runs Go tests, Android ARM64 builds, frontend build, shell syntax/migration tests, creates both .deb packages, checks package metadata/payload, generates SHA256SUMS and uploads artifacts.
- Version tags matching v* additionally publish build artifacts to the configured release repository if PUBLIC_RELEASE_TOKEN is present.
- The standalone Agent automatic updater is a separate Admin-published package channel. Yevqo All does not auto-update.

A green CI run does not verify physical Android installation, Termux service startup, background execution, DNS, Cloudflare OAuth, Tunnel routing or application health.

## Migration policy

Migration files live in migrations/ and are staged into the Control Plane data root by the package synchronizer. The runtime applies pending files in lexical order and stores each file's SHA-256 in schema_migrations.

- Name new migrations with the next zero-padded number, e.g. 041_feature_name.sql.
- Keep changes additive and safe for existing installs.
- Prefer idempotent DDL and explicit data backfills.
- MySQL DDL may implicitly commit; a Go transaction does not guarantee rollback of all DDL.
- The runtime fails closed if a file's contents differ from the hash recorded for an applied migration.
- Test SQL splitting and migration additive properties in internal/control/migrations_test.go.
- Validate upgrades against a disposable copy of a prior schema before release.

## Go / Agent rules

- Typed Agent commands and shared payload structs belong in internal/shared.
- Validate IDs, paths, ports, repository URLs, branch names and ownership before touching files/processes.
- Use bounded contexts for subprocesses and network requests.
- Prefer exec.Command with argument arrays; do not interpolate project-controlled input into shell command strings.
- Android fallbacks should be narrow (for example only on EACCES) and preserve argv, environment, cwd, IO, process groups and cancellation. Agent command execution uses shared helpers for start, stdout and combined-output paths; Control Plane Termux utilities use the matching helpers in internal/control/command_exec.go. Keep new external Termux command callsites on these helpers.
- A device operation is complete only after the Agent confirms it.
- Add deterministic tests for EACCES, cancellation, path traversal, concurrency and state transitions.

## Frontend rules

- Follow existing SvelteKit routes and shared API helpers.
- Backend authorization is authoritative; UI visibility is not an access boundary.
- Model loading, empty, pending, success and failure states explicitly.
- Do not show successful device operations before the Agent confirms them.
- Reuse the centralized graphite/cool-blue theme tokens in frontend/src/app.css.
- Remove inert controls or clearly mark them unavailable.

## Completion checklist

- [ ] Inspect relevant implementation and tests.
- [ ] Add regression coverage.
- [ ] Run Go tests, Android ARM64 cross-build and frontend build as relevant.
- [ ] Validate shell scripts and package payloads.
- [ ] Inspect CI for the exact commit.
- [ ] Update affected docs and root codex.md.
- [ ] State whether a physical Android test was performed.
- [ ] Do not deploy production or publish a release without explicit authorization.
