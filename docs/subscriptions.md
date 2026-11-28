# Yevqo platform subscriptions

These are platform subscriptions, separate from any future Hosting/provider plans.

## Default catalog

The additive migration `035_subscription_catalog.sql` seeds the following defaults only when a plan row does not already exist:

| Plan | Default price | Android Agent limit | REST API |
|---|---:|---:|---|
| Free | €0/month | 1 | Disabled |
| Pro | €5.99/month | Unlimited | Enabled |
| Advanced | €10.99/month | Unlimited | Enabled |

The catalog is stored in `subscription_plans`. Administrators can edit monthly EUR prices, Android Agent limits and REST API access from Admin → Subscriptions. Use `-1` for an unlimited Agent allowance. Free remains €0. Changes affect new Agent registrations and API authorization immediately; they do not automatically change account assignments or disconnect devices already registered above a newly lowered limit.

The public profile reads the same catalog from `GET /api/subscriptions`, so displayed prices and current Agent/API entitlements stay aligned with the server. Agent limits are enforced during device registration. REST API access is checked when managing API keys and for every Bearer API request. Disabling API access for a plan revokes active keys belonging to accounts on that plan.

Advanced currently inherits the same implemented API/device entitlements as Pro by default. Agent Network, expanded analytics, automation, security capabilities and additional resource limits remain planned; do not advertise them as active until implemented and verified.

## Account assignment

Until billing is integrated, an administrator assigns Free, Pro or Advanced manually from Admin → Users → user details. The primary administrator retains unlimited access. Blocked accounts remain blocked regardless of plan assignment.

## Billing status

Checkout, payment processing, recurring charges, invoices, cancellation, subscription periods and automatic plan activation are not implemented. Catalog prices are informational and do not initiate payment or create a paid subscription.
