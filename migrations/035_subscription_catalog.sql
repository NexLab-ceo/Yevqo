-- Editable platform subscription catalog. Existing account assignments are preserved.
CREATE TABLE IF NOT EXISTS subscription_plans (
    code VARCHAR(24) NOT NULL PRIMARY KEY,
    display_name VARCHAR(48) NOT NULL,
    price_cents INT UNSIGNED NOT NULL DEFAULT 0,
    currency CHAR(3) NOT NULL DEFAULT 'EUR',
    billing_period VARCHAR(16) NOT NULL DEFAULT 'month',
    max_agents INT NOT NULL DEFAULT 1 COMMENT '-1 means unlimited',
    api_enabled TINYINT(1) NOT NULL DEFAULT 0,
    sort_order INT NOT NULL DEFAULT 0,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    CONSTRAINT chk_subscription_plan_max_agents CHECK (max_agents = -1 OR max_agents >= 1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- Seed only missing rows so administrator edits survive upgrades.
INSERT IGNORE INTO subscription_plans
    (code, display_name, price_cents, currency, billing_period, max_agents, api_enabled, sort_order)
VALUES
    ('free', 'Free', 0, 'EUR', 'month', 1, 0, 10),
    ('pro', 'Pro', 599, 'EUR', 'month', -1, 1, 20),
    ('advanced', 'Advanced', 1099, 'EUR', 'month', -1, 1, 30);
