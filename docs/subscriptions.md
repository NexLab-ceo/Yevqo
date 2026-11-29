# Yevqo platform subscriptions

These are platform subscriptions, separate from any future Hosting/provider plans.

## Default catalog

The additive migration `035_subscription_catalog.sql` seeds the following defaults only when a plan row does not already exist:

| Plan | Default price | REST API |
|---|---:|---|
| Free | €0/month | Disabled |
| Pro | Free during development (temporarily €0/month) | Enabled |
| Advanced | €10.99/month | Enabled |

The catalog is stored in `subscription_plans` and is the single source of truth for the Admin UI, public profile and server-side entitlement checks. Administrators can edit monthly EUR prices and REST API access from Admin → Subscriptions. Every plan supports an unlimited number of connected devices; the legacy `max_agents` catalog field is retained for compatibility and is always stored as `-1`. Device counts are not a subscription entitlement. Free remains €0. Pro is temporarily €0 during development and any Free account can activate it from Profile; the server checks the catalog price inside a transaction, so free activation stops immediately when Pro's price is changed above zero. Once Pro has a non-zero price, self-service activation is disabled and checkout is available only when the separate billing server is configured. Catalog changes are returned by `GET /api/subscriptions` and affect API authorization immediately.

## Device resource policy

CPU and RAM on a user's own connected device are **not subscription quotas**. Yevqo must not impose CPU/RAM caps on devices that belong to users, nor reserve or throttle their hardware based on the user's plan. The device owner remains in control of how the device's resources are used. Yevqo may display reported CPU/RAM usage and provide informational high-load or low-memory warnings; monitoring must not silently turn into resource enforcement. Any future per-project process limits are optional, explicitly configured by that device's owner, and only available where the operating system/runtime can enforce them safely. Resource isolation and quotas on a separately provisioned Linux executor are a distinct feature and must be controlled by that executor's owner, not inferred from an Android user's subscription.

The public profile reads the public catalog (`name`, `price_cents`, `currency`, `billing_period`, `api_enabled`, and `sort_order`) from `GET /api/subscriptions`; the Admin page reads and writes the same catalog. The legacy `max_agents` field is returned as `-1` for compatibility and is never used to restrict pairing. The backend remains authoritative: the browser never supplies a price or entitlement to activation/checkout, and API-key/Bearer access reads the plan's current `api_enabled` value. REST API access is checked when managing API keys and for every Bearer API request. Disabling API access for a plan revokes active keys belonging to accounts on that plan.

Advanced currently inherits the same implemented API entitlement as Pro by default; all plans support unlimited devices. Agent Network, expanded analytics, automation, security capabilities and additional resource limits remain planned; do not advertise them as active until implemented and verified.

## Account assignment

During development, a user can activate the zero-priced Pro plan directly from Profile. Other plan assignments remain administrator-managed from Admin → Users → user details. The primary administrator retains unlimited access. Blocked accounts remain blocked regardless of plan assignment.

## External billing architecture

Payment collection is intentionally hosted on a **separate billing server**. Yevqo does not store card data, call a payment processor, or expose payment-provider credentials. The billing server owns checkout, payment methods, recurring invoices, refunds, tax/VAT and its provider webhooks. Yevqo remains the source of truth for platform access and receives signed subscription lifecycle events.

The Control Plane accepts events at `POST /api/subscriptions/webhook`. Configure `YEVQO_BILLING_WEBHOOK_SECRET` on the Yevqo server with a random secret of at least 32 characters. The billing server signs the exact UTF-8 request body using HMAC-SHA256 over `<unix_timestamp>.<raw_body>` and sends:
- `X-Yevqo-Timestamp`: Unix seconds; maximum clock skew is five minutes.
- `X-Yevqo-Signature`: lowercase hex HMAC-SHA256 (optionally prefixed with `sha256=`).

The event JSON contract includes: `event_id` (globally unique), `type`, `occurred_at` (RFC3339), `user_id` (Yevqo account ID), `plan` (`free`, `pro`, `advanced`), `provider`, `customer_id`, `subscription_id`, `status`, `current_period_start`, `current_period_end`, and `cancel_at_period_end`.

Supported event types are `subscription.activated`, `subscription.renewed`, `subscription.updated`, `subscription.canceled`, `subscription.expired`, and `subscription.payment_failed`. Yevqo verifies the signature and timestamp, validates the event, records event IDs transactionally, ignores duplicate and out-of-order events, stores the external subscription, and updates the account's plan only for accepted lifecycle transitions. Blocked accounts are never unblocked by billing events. Payment failures do not immediately remove paid access; the billing server must send `subscription.expired` when the paid period actually ends. Cancellation scheduled for period end preserves current access until the billing server sends the effective cancellation/expiry event.

Example signing input:

```text
HMAC_SHA256(secret, unix_timestamp + "." + raw_json_body)
```

The external service API is configured on the Yevqo Control Plane with:
- `YEVQO_BILLING_API_URL`: HTTPS origin of the separate billing service (no path).
- `YEVQO_BILLING_API_SECRET`: random shared secret of at least 32 characters. Yevqo signs outbound requests with the same timestamp/body HMAC scheme and sends the two headers above.
- `YEVQO_BILLING_WEBHOOK_SECRET`: inbound webhook secret; it may be a separate secret.
- `YEVQO_PUBLIC_URL`: public HTTPS origin of the Yevqo instance, used for checkout success/cancel and portal return URLs. Checkout/portal actions are shown only when all origins and secrets validate.

Yevqo exposes authenticated `POST /api/subscriptions/checkout` (body: `{"plan":"pro"}` or `{"plan":"advanced"}`), `POST /api/subscriptions/portal`, and `GET /api/subscriptions/current`. Checkout calls `POST /v1/checkout-sessions` on the external service with the Yevqo account ID, email, plan code/name, authoritative amount/currency from Yevqo's catalog, and success/cancel URLs. The service must return JSON containing an HTTPS `checkout_url` and optional `session_id`. Portal calls `POST /v1/customer-portal-sessions` with the linked external customer ID and must return an HTTPS `portal_url`. The external service must map the immutable Yevqo `account_id` from checkout metadata into subsequent signed webhook events; it must never accept a browser-supplied account ID as authoritative.

The billing server owns checkout UI, payment-provider credentials, payment methods, recurring invoices, refunds, tax/VAT and provider webhooks. Yevqo never stores card data or provider secrets. The external server API itself must be deployed and tested before self-service payments can be considered live.
