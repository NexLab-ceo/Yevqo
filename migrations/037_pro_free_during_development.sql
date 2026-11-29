-- Pro is free for all users during the development period.
-- Administrators can set a non-zero EUR price later from Admin -> Subscriptions.
UPDATE subscription_plans SET price_cents = 0 WHERE code = 'pro';
