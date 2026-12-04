# Yevqo Trust and Digital Signatures

## Goal

Protect the authenticity and integrity of Yevqo identities, releases, commands and important messages. A signature must make substitution detectable and identify the key that authorized an operation. This is a platform security foundation, not a legal electronic-signature service.

## Trust domains

Keep signing authorities separate. One compromised key must not automatically authorize every kind of action.

1. **Yevqo release root** — offline Ed25519 root public key pinned in trusted installers. Its private key is kept offline and is not stored on a Control Plane or Agent.
2. **Release signing key** — signs versioned release manifests and package digests. The root key authorizes and rotates release signing keys. CI must not receive the offline root private key.
3. **Control Plane command key** — signs command envelopes for a specific Yevqo installation. Agents trust it only after authenticated pairing and can reject/revoke it independently.
4. **Node identity key** — the existing per-node Ed25519 identity in `internal/cluster`. It identifies a future Control Plane node; it is not automatically a release or command authority.
5. **Agent/device identity** — a per-device key used to authenticate an Agent and bind responses to the paired device.
6. **User identity** — account authentication and, where needed, a user-held signing key for explicit approvals. Password/session authentication is not itself a digital signature.

Never reuse one private key across these domains. Public keys may be distributed; private keys must never be sent to Agents, browsers, logs, or source control.

## Signed command envelope

Every state-changing Control Plane → Agent command should eventually carry a versioned, canonical envelope containing:

- protocol version and signature algorithm;
- signing key ID and installation/issuer identity;
- target Agent device ID (audience);
- unique command ID and monotonically increasing issuer sequence;
- issue time and short expiry;
- typed command name and a digest of its canonical arguments;
- optional user/actor ID and authorization context;
- signature over the complete domain-separated envelope.

The Agent must verify the signature against a paired, non-revoked public key; verify the target device, protocol version, expiry and command type; reject duplicate command IDs/nonces and stale sequence numbers; and only then run the existing typed command validation and authorization. Replay state must survive Agent restarts. A failed or unknown signature is rejected closed and recorded without logging secrets.

Responses should bind the command ID, device identity, result status and output digest so a response cannot be substituted between commands or devices.

## Release and file authenticity

- Sign a canonical release manifest containing product, version, architecture, package filename, byte length, SHA-256 digest, minimum supported protocol and signing-key ID.
- Verify the manifest signature before trusting any package metadata; then verify the exact downloaded bytes and package identity before installation.
- Pin the release root public-key fingerprint in the installer. Do not fetch a new trust root from the same untrusted download location without an already trusted signature chain.
- Support key rotation through a manifest signed by the currently trusted root, with an explicit overlap/revocation policy.
- Apply the same signed-manifest pattern to CLI binaries, templates and other first-party executable artifacts where appropriate.
- SHA-256 remains useful for corruption detection, but a checksum downloaded beside an artifact is not proof of publisher identity.

## Identity, documents and source changes

- Provide public-key fingerprints and verification status for Yevqo installations, paired devices and signed releases.
- For optional document/file signing, sign the exact file bytes plus a small metadata envelope; verification must report signer, fingerprint, algorithm and whether the content changed.
- Git commit/tag signing can complement release signatures, but must not be confused with runtime command authorization.
- Never claim that these application signatures are a legally qualified electronic signature.

## Key lifecycle and recovery

- Generate keys with the operating system cryptographic random source.
- Store private keys in Termux private app storage with restrictive permissions; do not rely on shared `/sdcard` permission bits.
- Prefer Android hardware-backed keystore support only after a real Termux-compatible integration is designed and tested. Do not claim hardware protection for ordinary files.
- Provide explicit key enrollment, rotation, revocation, backup/recovery and device replacement flows.
- Loss or suspected compromise of a command key must allow immediate revocation and re-pairing. Recovery must not silently trust an unauthenticated replacement key.
- Audit key creation, enrollment, rotation, revocation, signature failures and rejected replays without recording private material.

## Threat boundaries

Signatures prevent undetected modification and impersonation by parties that do not possess a trusted private key. They do not protect against a fully compromised Control Plane process that can use its active signing key, a compromised Agent host, malicious authorized administrators, or a compromised build toolchain. Mitigate those risks with least privilege, short-lived command authorization, explicit approval for high-impact actions, key separation, secure updates, audit trails and recovery tests.

TLS, account/workspace authorization, typed Agent commands and existing pairing remain required. A valid signature never overrides resource ownership, role checks, command allowlists or destructive-operation safeguards.

## Implementation sequence

1. **Protocol design and vectors:** choose canonical serialization and domain separation; publish test vectors; define key IDs, revocation and compatibility rules.
2. **Release verification:** add offline-root-pinned manifest verification to the installer and Agent update path; test tampered files, wrong architecture, expired manifests, unknown keys and key rotation.
3. **Command signing:** add signed envelopes and durable replay protection to Control Plane/Agent WebSocket messages; test tampering, replay, wrong-device delivery, stale sequence, expiry, key revocation and Agent restart.
4. **Device/user identity:** enroll device keys during pairing and add optional user-held approvals for sensitive actions.
5. **Files and ecosystem:** add file/document verification and signed first-party template/catalog metadata.

Do not turn on mandatory command-signature enforcement until old/new protocol compatibility, safe key enrollment, recovery and rollback are tested. Do not add a cryptography dependency without checking the Go standard library and the Android ARM64/Termux toolchain first.

## Acceptance criteria

- Any modified command argument, target device, command ID or expiry invalidates the signature.
- Replayed commands remain rejected after Agent restart.
- A command signed for one device cannot execute on another.
- Revoked/unknown keys fail closed.
- A modified or substituted release package is rejected before installation.
- Key rotation and recovery work without trusting unsigned key material.
- Existing paired Agents have a documented, safe enrollment/upgrade path.
- Go tests, Android ARM64 cross-compilation, frontend CI and physical Xiaomi Pad 6 Termux tests pass before production enforcement.
