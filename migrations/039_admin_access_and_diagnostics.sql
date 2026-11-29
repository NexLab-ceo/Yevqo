-- Administrator-controlled public registration and site-wide diagnostic detail.
ALTER TABLE platform_settings
    ADD COLUMN IF NOT EXISTS registration_enabled TINYINT(1) NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS detailed_errors_enabled TINYINT(1) NOT NULL DEFAULT 1;
