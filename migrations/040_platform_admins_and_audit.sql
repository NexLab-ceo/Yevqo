-- Platform administrator accounts, immutable administrative audit trail.
CREATE TABLE IF NOT EXISTS platform_admins (
    user_id BIGINT UNSIGNED PRIMARY KEY,
    role ENUM('owner','admin','auditor') NOT NULL DEFAULT 'admin',
    created_by BIGINT UNSIGNED NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
    KEY idx_platform_admin_role (role),
    CONSTRAINT fk_platform_admin_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    CONSTRAINT fk_platform_admin_creator FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS platform_admin_audit (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    actor_user_id BIGINT UNSIGNED NULL,
    actor_role VARCHAR(16) NOT NULL DEFAULT '',
    action VARCHAR(160) NOT NULL,
    method VARCHAR(12) NOT NULL DEFAULT '',
    path VARCHAR(255) NOT NULL DEFAULT '',
    outcome ENUM('success','denied','failure') NOT NULL DEFAULT 'success',
    status_code SMALLINT UNSIGNED NOT NULL DEFAULT 0,
    ip VARCHAR(45) NOT NULL DEFAULT '',
    request_id VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    KEY idx_platform_admin_audit_created (created_at, id),
    KEY idx_platform_admin_audit_actor (actor_user_id, created_at),
    CONSTRAINT fk_platform_admin_audit_actor FOREIGN KEY (actor_user_id) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
