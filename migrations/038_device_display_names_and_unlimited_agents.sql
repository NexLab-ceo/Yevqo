-- Persist a user-facing device name independently from the Agent-reported hostname.
ALTER TABLE devices
    ADD COLUMN display_name VARCHAR(80) NOT NULL DEFAULT '' AFTER hostname;

-- Device counts are not subscription entitlements in Yevqo.
UPDATE subscription_plans SET max_agents = -1;
