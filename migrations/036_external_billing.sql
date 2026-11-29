-- External billing lifecycle. Payment collection remains on the separately operated billing service.
CREATE TABLE IF NOT EXISTS user_subscriptions (
    id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT UNSIGNED NOT NULL,
    plan_code VARCHAR(24) NOT NULL,
    status VARCHAR(24) NOT NULL,
    provider VARCHAR(48) NOT NULL DEFAULT 'external',
    external_customer_id VARCHAR(191) NULL,
    external_subscription_id VARCHAR(191) NOT NULL,
    current_period_start DATETIME NULL,
    current_period_end DATETIME NULL,
    cancel_at_period_end TINYINT(1) NOT NULL DEFAULT 0,
    last_event_at DATETIME NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    UNIQUE KEY uq_user_subscriptions_external (provider, external_subscription_id),
    KEY idx_user_subscriptions_user (user_id, status),
    CONSTRAINT fk_user_subscriptions_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT fk_user_subscriptions_plan FOREIGN KEY (plan_code) REFERENCES subscription_plans(code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS billing_webhook_events (
    event_id VARCHAR(191) NOT NULL PRIMARY KEY,
    event_type VARCHAR(64) NOT NULL,
    occurred_at DATETIME NOT NULL,
    processed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    payload_sha256 CHAR(64) NOT NULL,
    KEY idx_billing_webhook_processed (processed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
