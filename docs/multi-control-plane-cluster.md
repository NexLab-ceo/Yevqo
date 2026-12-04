# Yevqo Multi-Control Plane Cluster

## Status

**Target architecture / design specification. Initial isolated node-identity primitive implemented; consensus and clustered operation are not implemented.**

The current release remains a single-Control-Plane deployment. This document defines the future clustered mode and its safety requirements. A feature must not be described as available until its implementation, migrations, failure tests and Android/Termux validation are complete.

## Product goal

Several owner-operated Android/Termux phones form one logical Yevqo Control Plane cluster. Users open one panel and see one consistent platform, regardless of which healthy node serves the request.

Example initial topology:

| Node | Initial role | Hardware |
|---|---|---|
| Phone 01 | Bootstrap node; initially elected leader | Redmi 9 |
| Phone 02 | Replica / voter | Android phone |
| Phone 03 | Replica / voter | Android phone |

"Primary" is a current role, not a permanent identity. Any eligible voter may become leader after a safe election. Adding a phone must be an authenticated cluster-join operation, not a manual copy of a live data directory.

## Non-negotiable invariants

1. **One logical cluster identity.** Every node has a stable node ID, cluster ID, cluster membership epoch and cryptographic node identity.
2. **One authoritative write order.** Mutations are committed through a quorum-backed replicated log. A node must never acknowledge a mutation as committed before the required quorum has durably accepted it.
3. **No split-brain writes.** Only the elected leader with a valid quorum lease/term may propose mutations or dispatch globally exclusive work. A stale leader must self-fence.
4. **Linearizable coordination state.** Membership, leader terms, task leases, idempotency records, schema version and other coordination-critical metadata use a single consensus order.
5. **Explicit quorum behavior.** With three voters, two are required to make progress. One isolated node must become read-only/unavailable for writes; it must not elect itself and accept conflicting mutations. Two surviving nodes can continue only if they can communicate and form a majority.
6. **No unsafe multi-master SQL.** The current local MariaDB database must not be copied between phones or opened as three independent writable databases. MariaDB is not made safe by file sync, periodic dumps or last-write-wins replication.
7. **Recoverable work.** Background jobs are claimed with expiring leases, monotonically increasing fencing tokens and idempotency keys. A replacement leader may retry work only when the old worker is fenced from committing side effects.
8. **Secrets stay protected.** Pairing tokens, session cookies, API keys, encrypted integration credentials and encryption keys must not be replicated in plaintext or exposed in node status.
9. **Agent ownership remains separate.** Customer workload Agents are not Control Plane voters. A worker phone does not become a cluster node merely by pairing as an Agent.
10. **Safe upgrade protocol.** Cluster membership and schema changes are versioned, rolling-upgrade compatible and blocked when a node has an incompatible protocol/schema version.

## Proposed logical architecture

- **Panel/API nodes:** any healthy Control Plane node may serve HTTP and static UI traffic. Reads may be served locally when their consistency level is explicit; writes are forwarded to or proposed through the current leader.
- **Consensus group:** a small embedded consensus implementation (Raft-style) manages terms, voting, membership and a durable ordered command log. The implementation choice must be validated for Go 1.21, Android ARM64, Termux filesystem semantics and low-memory phones before adoption.
- **Replicated state machine:** committed commands update the authoritative platform state deterministically. Nodes apply the same committed entries in the same order.
- **Local read model:** each node maintains a local query/read model derived from committed entries. It may lag; APIs must expose or internally enforce the required consistency level.
- **Task scheduler:** leader assigns work with leases and fencing tokens. Tasks are divided into globally exclusive coordination jobs and device-local operations. Device-local Agent commands remain routed to the owning Agent.
- **Health and membership:** authenticated heartbeats report node reachability, build/protocol version, applied log index, disk availability and resource pressure. A timeout is a suspicion, not proof of death; quorum voting decides leadership.
- **Ingress:** users need one stable URL. Initially this can be a single entry point that forwards to a healthy node; automatic ingress failover is a separate concern and must not be confused with consensus failover.

## Data ownership and replication boundaries

### Replicate through the consensus log

- cluster membership, node roles and node certificates/revocations;
- leader term and committed log index;
- global settings and platform configuration;
- account/workspace/device metadata and authorization changes;
- deployment/task intent, idempotency keys, lease state and terminal results;
- audit events and schema/protocol compatibility state;
- references and checksums for immutable artifacts.

### Do not blindly replicate

- live MariaDB data directories or database files;
- Agent site files, build workspaces or customer application data;
- ephemeral WebSocket connections, process IDs, local sockets or temporary files;
- unencrypted credentials, private keys or session secrets;
- device-local telemetry buffers as if they were globally authoritative.

Large artifacts and backups require a separate content-addressed transfer/replication protocol with checksums, resumable chunks, retention and explicit ownership. They are not consensus-log payloads.

## Database migration strategy

The current application uses a single local MySQL/MariaDB database and applies SQL migrations during startup. This is not a clustered database design.

The cluster project must first extract the platform's authoritative write model and classify tables by consistency/ownership. Do not start three existing Control Plane binaries against independent MariaDB instances and call that replication.

A migration plan must choose and test one of these approaches before implementation:
- a consensus-backed state store with local materialized SQL read models; or
- a supported replicated SQL topology with proven Android/Termux compatibility and strict single-writer/fencing semantics.

No database engine or replication product is approved by this document. The choice requires an ARM64 Termux prototype, recovery tests and resource measurements. Existing single-node installations must retain a tested migration/rollback path.

## Raft dependency and toolchain gate

The current repository declares Go 1.21 in `go.mod`; the source CI currently uses Go 1.22. A dependency must be evaluated against both the actual Android ARM64 cross-build and the Termux runtime/storage constraints.

A source review on 2026-12-04 found:

- etcd Raft v3.5.36 declares Go 1.26. Its v3.5.17 release declared Go 1.22. The library implements the consensus state machine but deliberately leaves network transport and durable storage to the application. Its Ready processing contract requires durable state/log writes before sending messages and ordered application of committed entries. References: https://pkg.go.dev/go.etcd.io/etcd/raft/v3 and https://github.com/etcd-io/etcd/blob/v3.5.36/raft/go.mod
- HashiCorp Raft v1.8.0 declares Go 1.25; v1.7.3 declares Go 1.20. The project provides transport and storage interfaces, but still needs a durable LogStore/StableStore. The current raft-boltdb/v2 v2.4.2 module declares Go 1.26 and uses the pure-Go bbolt backend. References: https://pkg.go.dev/github.com/hashicorp/raft, https://github.com/hashicorp/raft/blob/v1.8.0/go.mod and https://pkg.go.dev/github.com/hashicorp/raft-boltdb/v2

**No Raft dependency is selected yet.** Pinning an older release only to preserve the current toolchain is not accepted without checking maintenance/security support. Before selection, compare a deliberate Go toolchain baseline update against a supported alternative, then verify Android ARM64 compilation, Termux filesystem durability, restart recovery, memory/CPU/write amplification and the full three-node fault suite. Do not add a Raft dependency or connect it to production state until this gate is resolved.

## Election, failure and partition behavior

- Election uses monotonically increasing terms and majority voting; votes are persisted before they are acknowledged.
- A candidate must have an up-to-date committed log. A node with stale state cannot win over a more up-to-date voter.
- The leader must periodically confirm quorum. If quorum is lost, it stops accepting writes and stops dispatching new globally exclusive tasks.
- Nodes reject commands carrying an older term or fencing token.
- A partition of 1 node versus 2 nodes leaves the isolated node unable to commit. The majority partition may elect a leader.
- On recovery, the isolated node catches up from a snapshot plus log entries; it never merges conflicting writes.
- If two of three phones are off, the remaining phone may serve explicitly stale/read-only data but cannot safely commit cluster writes.
- Android process suspension, battery optimization and network flapping are expected failure modes. Heartbeat timeouts must be conservative and elections must avoid rapid churn.

## Rollout plan

### Phase 0 — Architecture and compatibility (current)
- Document invariants, current single-node limits, trust boundaries and failure semantics.
- Inventory every mutation path, scheduler, WebSocket, session, database table and local file dependency.
- Define node identity, membership protocol, consistency classes and upgrade compatibility.

### Phase 1 — Three-node consensus prototype
- [x] Add an isolated Go package for durable Ed25519 node identity, stable ID derivation, private file permissions and signed-message verification; this is a prerequisite only, not peer authentication or cluster membership.
- [ ] Select and validate a maintained Raft implementation for Go 1.21, Android ARM64 and Termux before implementing elections, the append-only log, snapshots and authenticated peer transport.
- Test deterministic elections, restart recovery, log truncation, stale leader fencing, partitions and clock-independent safety.
- Run on Android ARM64/Termux and measure RAM, CPU, storage writes and battery impact.
- Do not connect production account or deployment writes yet.

### Phase 2 — Cluster control-plane metadata
- Replicate membership, leader state, configuration and idempotent task metadata.
- Add node status UI and authenticated join/remove/recovery flows.
- Keep existing application data single-writer until each data domain has a tested replication design.

### Phase 3 — Application integration
- Classify each database table and API mutation.
- Introduce leader-routed writes and local read models where appropriate.
- Move schedulers and global jobs behind quorum-backed leases/fencing.
- Ensure WebSocket Agent connections can reconnect to any node without losing command identity or replay guarantees.

### Phase 4 — Failover and operations
- Add stable ingress failover, snapshot/restore, node replacement and rolling upgrades.
- Test phone shutdown, app process kill, network partition, delayed/reordered messages, disk full, corrupted snapshot, stale node rejoin and simultaneous restart.
- Publish clear degraded-mode behavior and recovery diagnostics.

### Phase 5 — Production readiness
- Run soak tests on three real Android phones.
- Verify data consistency and no duplicate deployments/commands under leader changes.
- Measure resource budgets on Redmi 9-class hardware.
- Enable clustered mode only through an explicit opt-in with verified backup and rollback.

## Acceptance criteria

- Exactly one leader can commit at a time under all tested partitions.
- A 3-voter cluster continues writes after any one voter is lost, provided the other two can communicate.
- A minority partition cannot commit writes or dispatch globally exclusive jobs.
- A restarted or partitioned former leader is fenced until it catches up and rejoins.
- Every committed mutation survives any single-node loss.
- Task retries do not duplicate deployment side effects.
- A new node joins from authenticated snapshot/log catch-up without copying live database files.
- Existing single-node Yevqo installations continue to work unchanged until an explicit, backed-up cluster conversion.
- Go tests, Android ARM64 cross-compilation, frontend CI and physical three-phone Termux fault-injection tests pass.

## Current limitations

The current Control Plane initializes one local MariaDB database, applies migrations locally, owns an in-process WebSocket hub and starts an in-process backup scheduler. It is a single-node architecture today. Existing Agents are workload workers, not Control Plane replicas. A durable local Ed25519 node-identity primitive now exists in `internal/cluster`; it does not establish trusted membership or peer transport. No leader election, consensus log, replicated database, cluster membership, quorum scheduler or automatic Control Plane failover is implemented yet.
