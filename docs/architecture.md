# Yevqo architecture

## Current release: single Control Plane

The currently implemented deployment is a single central Control Plane operated by the project owner. It runs on the owner's Android device in Termux. It hosts the web application/API, authentication, local MariaDB database, orchestration scheduler and Agent WebSocket endpoint.

Users open the panel in an ordinary browser. Each user connects their own Android/Termux device using the standalone Yevqo Agent. Builds, application processes and site files run on the connected user's device; the owner's phone does not provide customer compute by default.

The current Control Plane is **not highly available**. It has one local database, an in-process WebSocket hub and an in-process scheduler. If the Control Plane phone or its database is unavailable, the panel and new orchestration requests are unavailable. Existing workloads on user devices may continue independently, depending on their local process supervision, network and power state.

## Future target: Multi-Control Plane cluster

Yevqo's planned scale-out architecture is a cluster of owner-operated Android/Termux Control Plane nodes that presents one logical panel and one consistent platform state. The first target topology is three Android devices: one primary and two replicas.

This target is **not implemented in the current release**. The first isolated building block now exists: `internal/cluster` persists a stable Ed25519 node identity with private file permissions and supports signed-message verification. This does not yet authenticate peers or create cluster membership. The full target still requires quorum-backed leader election, a durable replicated command log, stale-leader fencing, authenticated membership, replicated metadata/read models, idempotent task leases and a tested recovery/upgrade protocol. The existing local MariaDB database must not be copied between phones or treated as multi-master. See [Multi-Control Plane Cluster](multi-control-plane-cluster.md) for invariants, failure behavior, data boundaries, rollout phases and acceptance tests.

## Trust and signatures

The existing Ed25519 node identity is only a node-identity primitive. It is not yet a general Yevqo signature system and is not wired into Agent command authorization or release verification.

The target trust architecture separates offline release-root, release-signing, Control Plane command, Control Plane node, Agent/device and optional user-held keys. Signed command envelopes must bind the exact typed command, arguments, target device, command ID, expiry and sequence, with durable replay rejection. Signed release manifests must bind package bytes, version and architecture to a pinned trust root. See [Yevqo Trust and Digital Signatures](trust-and-signatures.md).

No mandatory signature enforcement is active yet. Existing Agent pairing, TLS, server-side authorization and typed command validation remain the current security boundaries. The trust design must be implemented in compatibility-safe stages and physically tested on the Xiaomi Pad 6 before enforcement.

## Trust boundaries and workload ownership

- Control Plane cluster nodes belong to the platform operator and run the Yevqo coordination service.
- Customer workload Agents belong to users and execute workloads on their own devices.
- A workload Agent is not a Control Plane voter and cannot join the cluster merely by pairing.
- Account, workspace, project, device, deployment, log and secret access must be authorized and tenant-scoped on the server side. UI filtering is not an authorization boundary.
- Node-to-node membership and peer traffic require independent authenticated identities and revocation. User Agent pairing tokens must not be reused as cluster credentials.
- Projects and environments do not create Linux users, Android profiles, containers or separate kernels. Site processes run under the Termux app identity.

## Explicit non-goals

- Requiring a VPS or paid external compute for the Control Plane.
- Running customer workloads on the operator's phones by default.
- Treating periodic file/database copying as safe replication.
- Allowing multiple independent leaders to accept writes during a network partition.
- Claiming high availability before quorum, recovery and three-device fault-injection tests pass.
- Treating a checksum, TLS connection or unsigned download as proof of Yevqo publisher identity.
- Claiming legal electronic-signature status for Yevqo's cryptographic signatures.

This document distinguishes current implementation from the future target. Feature availability must be verified in code and tests, not inferred from the roadmap.
