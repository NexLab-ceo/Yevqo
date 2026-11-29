package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitSQLRespectsQuotedSemicolonsAndComments(t *testing.T) {
	script := `-- leading comment
CREATE TABLE sample (value VARCHAR(32) DEFAULT 'a;b');
/* middle comment; ignored */
INSERT INTO sample(value) VALUES ("x;y"); -- trailing comment
`

	got := splitSQL(script)
	if len(got) != 2 {
		t.Fatalf("splitSQL returned %d statements, want 2: %#v", len(got), got)
	}
	if !strings.Contains(got[0], "'a;b'") || !strings.Contains(got[1], "\"x;y\"") {
		t.Fatalf("quoted semicolons were not preserved: %#v", got)
	}
}

func TestSplitSQLHandlesEscapedQuotesBackticksAndHashComments(t *testing.T) {
	script := "INSERT INTO t VALUES ('it\\'s; safe'); INSERT INTO t VALUES ('it''s; safe'); SELECT `semi;colon`; # ignored; comment\nSELECT 4;"
	got := splitSQL(script)
	if len(got) != 4 {
		t.Fatalf("splitSQL returned %d statements, want 4: %#v", len(got), got)
	}
	for i, want := range []string{"it\\'s; safe", "it''s; safe", "`semi;colon`", "SELECT 4"} {
		if !strings.Contains(got[i], want) {
			t.Errorf("statement %d lost quoted content %q: %q", i+1, want, got[i])
		}
	}
}

func TestCoreMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "000_core.sql")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read core migration: %v", err)
	}

	statements := splitSQL(string(content))
	if len(statements) != 5 {
		t.Fatalf("core migration has %d statements, want 5", len(statements))
	}

	for i, statement := range statements {
		normalized := strings.ToLower(strings.TrimSpace(statement))
		if !strings.HasPrefix(normalized, "create table if not exists ") {
			t.Errorf("statement %d is not additive CREATE TABLE IF NOT EXISTS: %q", i+1, statement)
		}
		for _, forbidden := range []string{"drop table", "truncate table", "delete from"} {
			if strings.Contains(normalized, forbidden) {
				t.Errorf("statement %d contains destructive SQL %q", i+1, forbidden)
			}
		}
	}
}

func TestProjectEnvironmentDatabaseMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "022_project_environment_databases.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read project environment database migration: %v", err) }
	statements := splitSQL(string(content))
	if len(statements) != 1 { t.Fatalf("migration has %d statements, want 1", len(statements)) }
	normalized := strings.ToLower(strings.TrimSpace(statements[0]))
	if !strings.HasPrefix(normalized, "create table if not exists project_environment_database_servers ") {
		t.Fatalf("migration must create the environment database assignment table additively: %q", statements[0])
	}
	for _, required := range []string{"primary key", "foreign key (project_id)", "foreign key (environment_id)", "foreign key (database_server_id)", "on delete cascade"} {
		if !strings.Contains(normalized, required) { t.Errorf("migration is missing %q", required) }
	}
	for _, forbidden := range []string{"drop table", "truncate table", "delete from", "drop column", "alter table"} {
		if strings.Contains(normalized, forbidden) { t.Errorf("migration contains non-additive SQL %q", forbidden) }
	}
}

func TestP2MigrationIsAdditiveAndContainsPlatformTables(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "020_p2_platform_foundations.sql")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read P2 migration: %v", err)
	}
	statements := splitSQL(string(content))
	wantTables := []string{
		"preview_deployments",
		"build_executors",
		"build_jobs",
		"app_templates",
		"workspace_members",
		"audit_logs",
	}
	if len(statements) != len(wantTables) {
		t.Fatalf("P2 migration has %d statements, want %d", len(statements), len(wantTables))
	}
	for i, table := range wantTables {
		normalized := strings.ToLower(strings.TrimSpace(statements[i]))
		if !strings.HasPrefix(normalized, "create table if not exists "+table+" ") {
			t.Errorf("statement %d must create %s additively, got %q", i+1, table, statements[i])
		}
		for _, forbidden := range []string{"drop table", "truncate table", "delete from", "drop column"} {
			if strings.Contains(normalized, forbidden) {
				t.Errorf("statement %d contains destructive SQL %q", i+1, forbidden)
			}
		}
	}
}

func TestProjectEnvironmentDatabaseInstancesMigrationIsAdditiveAndScoped(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "024_project_environment_database_instances.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read project environment database instances migration: %v", err) }
	statements := splitSQL(string(content))
	if len(statements) != 3 { t.Fatalf("migration has %d statements, want 3", len(statements)) }
	normalized := strings.ToLower(strings.Join(statements, "\n"))
	for _, required := range []string{"alter table project_environments","add unique key uq_project_environments_project_id_id (project_id, id)","create table if not exists project_environment_databases","primary key (project_id, database_id)","foreign key (project_id, environment_id)","references project_environments(project_id, id)","foreign key (database_id)","having count(distinct eds.environment_id) = 1"} {
		if !strings.Contains(normalized, required) { t.Errorf("migration is missing %q", required) }
	}
	for _, forbidden := range []string{"drop table","truncate table","delete from","drop column"} { if strings.Contains(normalized, forbidden) { t.Errorf("migration contains destructive SQL %q", forbidden) } }
}

func TestDeviceAlertStateMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "025_device_alert_state.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read device alert migration: %v", err) }
	statements := splitSQL(string(content))
	if len(statements) != 1 { t.Fatalf("migration has %d statements, want 1", len(statements)) }
	normalized := strings.ToLower(strings.Join(statements, "\n"))
	for _, required := range []string{"create table if not exists device_alert_state","primary key (device_id, alert_key)","foreign key (device_id)","foreign key (user_id)","last_value","updated_at"} {
		if !strings.Contains(normalized, required) { t.Errorf("migration is missing %q", required) }
	}
	for _, forbidden := range []string{"drop table","truncate table","delete from","drop column"} {
		if strings.Contains(normalized, forbidden) { t.Errorf("migration contains destructive SQL %q", forbidden) }
	}
}

func TestCloudflareTunnelRouteMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "026_cloudflare_tunnel_routes.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read Cloudflare tunnel route migration: %v", err) }
	statements := splitSQL(string(content))
	if len(statements) != 2 { t.Fatalf("migration has %d statements, want 2", len(statements)) }
	normalized := strings.ToLower(strings.Join(statements, "\n"))
	for _, required := range []string{"alter table cloudflare_accounts","add column account_id","create table if not exists site_cloudflare_routes","primary key (device_id, site_id)","unique key uq_site_cloudflare_routes_user_hostname"} {
		if !strings.Contains(normalized, required) { t.Errorf("migration is missing %q", required) }
	}
	for _, forbidden := range []string{"drop table","truncate table","delete from","drop column"} { if strings.Contains(normalized, forbidden) { t.Errorf("migration contains destructive SQL %q", forbidden) } }
}

func TestCloudflareRouteIngressModeMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "027_cloudflare_route_ingress_mode.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read Cloudflare route ingress mode migration: %v", err) }
	statements := splitSQL(string(content))
	if len(statements) != 1 { t.Fatalf("migration has %d statements, want 1", len(statements)) }
	normalized := strings.ToLower(strings.TrimSpace(statements[0]))
	for _, required := range []string{"alter table site_cloudflare_routes", "add column ingress_managed tinyint(1) not null default 1"} {
		if !strings.Contains(normalized, required) { t.Errorf("migration is missing %q", required) }
	}
	for _, forbidden := range []string{"drop table", "truncate table", "delete from", "drop column"} {
		if strings.Contains(normalized, forbidden) { t.Errorf("migration contains destructive SQL %q", forbidden) }
	}
}

func TestAgentPairingTokenMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "023_agent_pairing_tokens.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read Agent token migration: %v", err) }
	statements := splitSQL(string(content))
	if len(statements) != 1 { t.Fatalf("migration has %d statements, want 1", len(statements)) }
	normalized := strings.ToLower(strings.Join(statements, "\n"))
	for _, required := range []string{"create table if not exists agent_tokens","user_id bigint unsigned not null primary key","token_hash char(64) not null unique","revoked_at timestamp null","references users(id) on delete cascade"} {
		if !strings.Contains(normalized, required) { t.Errorf("migration is missing %q", required) }
	}
	for _, forbidden := range []string{"drop table","truncate table","delete from","drop column","alter table users"} {
		if strings.Contains(normalized, forbidden) { t.Errorf("migration contains destructive SQL %q", forbidden) }
	}
}


func TestOneTimeDevicePairingMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "033_device_pairing_codes.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read device pairing migration: %v", err) }
	normalized := strings.ToLower(strings.Join(splitSQL(string(content)), "\\n"))
	for _, required := range []string{"create table if not exists agent_pairing_codes","code_hash char(64) not null primary key","expires_at datetime not null","used_at datetime null","create table if not exists device_agent_tokens","device_id varchar(128) not null primary key","token_hash char(64) not null unique","references users(id) on delete cascade"} {
		if !strings.Contains(normalized, required) { t.Errorf("migration is missing %q", required) }
	}
	for _, forbidden := range []string{"drop table","truncate table","delete from","drop column"} {
		if strings.Contains(normalized, forbidden) { t.Errorf("migration contains destructive SQL %q", forbidden) }
	}
}

func TestPlatformAdminMigrationIsAdditive(t *testing.T) {
	path := filepath.Join("..", "..", "migrations", "040_platform_admins_and_audit.sql")
	content, err := os.ReadFile(path)
	if err != nil { t.Fatalf("read platform admin migration: %v", err) }
	statements := splitSQL(string(content))
	if len(statements) != 2 { t.Fatalf("migration has %d statements, want 2", len(statements)) }
	required := [][]string{
		{"create table if not exists platform_admins", "primary key", "enum('owner','admin','auditor')", "foreign key (user_id)", "references users(id)"},
		{"create table if not exists platform_admin_audit", "actor_user_id", "outcome enum('success','denied','failure')", "request_id", "foreign key (actor_user_id)"},
	}
	for i, statement := range statements {
		normalized := strings.ToLower(strings.TrimSpace(statement))
		for _, token := range required[i] {
			if !strings.Contains(normalized, token) { t.Errorf("statement %d is missing %q", i+1, token) }
		}
		for _, forbidden := range []string{"drop table", "truncate table", "delete from", "drop column"} {
			if strings.Contains(normalized, forbidden) { t.Errorf("statement %d contains destructive SQL %q", i+1, forbidden) }
		}
	}
}

func TestPlatformAdminReadOnlyRolePolicy(t *testing.T) {
	for _, method := range []string{"GET", "HEAD"} {
		if !platformAdminRequestAllowed("auditor", method) { t.Errorf("auditor should be allowed to read with %s", method) }
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if platformAdminRequestAllowed("auditor", method) { t.Errorf("auditor must not mutate with %s", method) }
		if !platformAdminRequestAllowed("admin", method) { t.Errorf("admin should be allowed to mutate with %s", method) }
	}
}

func TestPlatformAdminAuditOutcome(t *testing.T) {
	cases := map[int]string{200:"success", 302:"success", 400:"failure", 500:"failure", 401:"denied", 403:"denied"}
	for status, want := range cases {
		if got := platformAdminAuditOutcome(status); got != want { t.Errorf("status %d outcome = %q, want %q", status, got, want) }
	}
}

func TestMigrationContentHashDetectsEditedAppliedMigration(t *testing.T) {
	original := []byte("CREATE TABLE example (id BIGINT);\n")
	applied := migrationContentHash(original)
	if err := verifyAppliedMigrationChecksum("041_example.sql", applied, original); err != nil {
		t.Fatalf("unchanged applied migration was rejected: %v", err)
	}
	changed := []byte("CREATE TABLE example (id BIGINT, name VARCHAR(64));\n")
	if err := verifyAppliedMigrationChecksum("041_example.sql", applied, changed); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("edited applied migration must fail with checksum mismatch, got: %v", err)
	}
}

