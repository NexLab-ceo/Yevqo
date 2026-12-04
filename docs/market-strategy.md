# Yevqo market strategy

## Objective

Build Yevqo into the leading Android-first, self-hosted application platform. The objective is durable market leadership earned through product quality, trust, developer experience and an ecosystem—not illegal exclusion, deception, sabotage or artificial lock-in.

## Category and positioning

**Category:** Android-first self-hosted PaaS.

**Positioning:** Run a developer platform from an Android phone, while each customer supplies and controls their own Android/Termux workload devices. The Control Plane owner's phone coordinates the platform; it is not customer compute.

**Core promise:** No mandatory VPS, no Docker/Podman requirement on the phone, and one coherent workflow for connecting devices, deploying applications and operating them.

The Multi-Control Plane cluster is a future capability. It must not be used in marketing as an available high-availability feature until consensus, replicated state, failover and three-device fault tests are complete.

## Initial customer

Start narrowly with developers and technical hobbyists who:
- already use Android/Termux or have an always-on Android device;
- want to host small services or personal projects without renting a VPS;
- are comfortable testing early software and reporting logs;
- value control over their own compute and data.

Do not initially promise production-grade uptime for workloads that require conventional data-center availability. Be explicit about Android power, background execution, storage and network limitations.

## Differentiation

1. **Android-native operation:** Termux is the execution environment, not merely a mobile client.
2. **Customer-owned compute:** workload Agents run on devices connected by each customer; the operator's phone is not a shared compute pool.
3. **Low-friction pairing:** one-time device pairing and a clear first-deploy path.
4. **One operating workflow:** projects, Git deployments, logs, backups and device operations in one panel.
5. **Small-device efficiency:** measure memory, CPU, storage writes, battery impact and recovery on real low-end Android hardware.
6. **Honest reliability:** distinguish single-node today from the planned cluster; never market unverified failover.

## Defensible product moat

Build advantages that compound with real usage:

- A tested Android/Termux compatibility matrix across device classes and Android versions.
- A reliable Agent with safe pairing, updates, reconnects, deployment recovery and backups.
- A useful catalog of verified templates and deployment recipes.
- Excellent documentation, diagnostics and copyable troubleshooting reports.
- Stable APIs and a CLI so users can automate their own workflows.
- A community that contributes templates, bug reports and integrations.
- Portable project data and documented export/restore paths. Trust and easy migration are product advantages, not weaknesses.

Do not rely on proprietary data lock-in or making cancellation/export difficult.

## First launch loop

### Private test

Recruit five technically curious testers. Give each a clear test goal:
- install and pair an Android Agent;
- deploy a small static or Go application from Git;
- inspect logs and device metrics;
- restart/redeploy and confirm recovery;
- report failures with device model, Android version and redacted diagnostics.

Track each tester from invitation through first successful deploy. Fix onboarding blockers before adding more users.

### Public discovery

Use short demonstration videos to show real workflows, not concept mockups:
- phone-to-phone pairing;
- a real Git deployment;
- logs and recovery after an Agent restart;
- how customer-owned compute differs from a VPS;
- honest limitations and what is still being built.

The first audience milestone is 100 relevant followers, not vanity views. Each post should direct interested developers to a changelog, documentation page or tester application when that flow is ready.

### Expansion

After the first five testers complete the workflow:
- publish a public issue/roadmap process;
- invite the next 10–20 users;
- publish compatibility results and known limitations;
- expand only when support volume and deployment reliability remain manageable.

## Product metrics

Measure these before optimizing for sign-ups:

| Metric | Why it matters |
|---|---|
| Time from install to first paired Agent | Onboarding friction |
| Time from pairing to first successful deploy | Core value realization |
| Successful deploy rate | Product reliability |
| Agent reconnect/recovery success | Android operational resilience |
| 7-day active workspace retention | Whether users return |
| Backup creation and restore success | Trust and recoverability |
| Support issues per active tester | Ability to scale support |
| Android resource use by device class | Feasibility on low-end phones |

Do not inflate metrics with demo data or count a deploy as successful before the Agent confirms it.

## Monetization principles

Keep the product freemium and ad-free. Do not set final prices until the first users reveal which capabilities they value and support costs are understood. Paid plans should charge for meaningful platform value, not for artificial restrictions that make the free product unreliable. The current repository policy says all plans allow unlimited connected Android devices; pricing work must respect that policy unless the product owner deliberately revises it.

Before enabling payments, verify the legal entity, payment-provider eligibility, tax and consumer requirements for the operating country. Do not collect payment details until the billing flow and refund/support policies are ready.

## 90-day execution sequence

### Days 1–30: Reliability
- Finish and test Agent pairing, Git deploy, restart/recovery and backups on physical Android devices.
- Fix the highest-impact first-run blockers.
- Publish a clear installation and troubleshooting guide.
- Keep the Control Plane single-node until the cluster prototype is safe.

### Days 31–60: Closed beta
- Complete the five-tester loop.
- Measure onboarding and deployment success.
- Add the most requested templates and diagnostics.
- Publish weekly changelog and short real-device demonstrations.

### Days 61–90: Repeatable acquisition
- Expand to 10–20 testers only if support and reliability targets hold.
- Improve docs, template discovery and project onboarding.
- Validate willingness to pay before finalizing plan limits/prices.
- Continue the Multi-Control Plane prototype separately from production state.

## Release gates

Do not announce general availability until:
- a clean Android/Termux install and upgrade are verified on physical devices;
- Agent pairing, deploy, restart, backup and restore have successful end-to-end tests;
- secrets, tenant authorization and destructive operations pass a security review;
- support and incident-reporting paths exist;
- published claims match tested behavior.

Market leadership is a long-term outcome of repeatedly passing these gates and earning user trust.


## Trust-led ecosystem strategy

Digital authenticity is a product differentiator and a long-term trust moat, not a claim of market exclusivity:

- Make verified Agent pairing, signed releases and tamper-evident command execution part of the core experience.
- Publish stable APIs, signed template metadata and a compatibility matrix so community integrations can grow without surrendering user control.
- Build a portable ecosystem: users can export projects and data, verify artifacts independently and migrate away. Trust, quality and network effects should retain users—not artificial lock-in.
- Earn leadership through reliability, security, Android/Termux expertise, excellent onboarding, community contributions and a growing catalog of verified integrations.
- Never sabotage competitors, mislead users, block lawful interoperability or make cancellation/export difficult.

The security roadmap is specified in [Yevqo Trust and Digital Signatures](trust-and-signatures.md). These are planned capabilities until implementation and device tests pass.
