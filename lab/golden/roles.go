package golden

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"
)

// Least-privilege lab roles. Migrations, attacks and the correctness trial run
// as RehearseRole (owner of the clone only); probes run as ProbeRole. The admin
// connection is used only for CREATE/DROP DATABASE, clone preparation, the
// lease, and read-only monitoring (pg_stat_activity).
const (
	RehearseRole = "pgairlock_rehearse"
	ProbeRole    = "pgairlock_probe"
)

// Credential is a role name and its password.
type Credential struct {
	User     string `json:"user"`
	Password string `json:"password"`
}

// LabConfig is the local lab config file (never in the repository).
type LabConfig struct {
	Rehearse Credential `json:"rehearse"`
	Probe    Credential `json:"probe"`
}

// EnvLabConfig overrides the lab config path.
const EnvLabConfig = "PGAIRLOCK_LAB_CONFIG"

// DefaultLabConfigPath is $PGAIRLOCK_LAB_CONFIG or ~/.config/pgairlock/lab.json.
func DefaultLabConfigPath() string {
	if p := os.Getenv(EnvLabConfig); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "pgairlock", "lab.json")
}

// LoadLabConfig reads the lab config file.
func LoadLabConfig(path string) (LabConfig, error) {
	var c LabConfig
	b, err := os.ReadFile(path)
	if err != nil {
		return c, fmt.Errorf("lab config %s: %w (run lab init)", path, err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("lab config %s: %w", path, err)
	}
	if c.Rehearse.User == "" || c.Probe.User == "" {
		return c, fmt.Errorf("lab config %s: missing roles", path)
	}
	return c, nil
}

func password() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// dangerousRoles are predefined roles that must never be granted to the lab roles.
var dangerousRoles = []string{"pg_execute_server_program", "pg_read_server_files", "pg_write_server_files", "pg_signal_backend",
	"pg_read_all_data", "pg_write_all_data", "pg_monitor", "pg_read_all_settings", "pg_read_all_stats", "pg_create_subscription",
	"pg_checkpoint", "pg_use_reserved_connections", "pg_maintain"}

// EnsureRoles creates or repairs the lab roles (NOSUPERUSER NOCREATEDB
// NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT, member of no role) and
// stores their passwords in the config file at path (mode 0600). Existing
// passwords in the file are kept; otherwise new random ones are generated.
func EnsureRoles(ctx context.Context, admin *pgx.Conn, path string) (LabConfig, error) {
	return EnsureRolesNamed(ctx, admin, path, RehearseRole, ProbeRole)
}

// EnsureRolesNamed is EnsureRoles with the role names to use when the config
// file at path does not exist yet (an existing file keeps its names).
// Integration tests use it with their own role names, so they never alter the
// shared lab roles.
func EnsureRolesNamed(ctx context.Context, admin *pgx.Conn, path, rehearse, probe string) (LabConfig, error) {
	if rehearse == "" || probe == "" || rehearse == probe {
		return LabConfig{}, fmt.Errorf("lab roles: need two distinct role names, got %q and %q", rehearse, probe)
	}
	cfg, err := LoadLabConfig(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return LabConfig{}, err
		}
		cfg = LabConfig{Rehearse: Credential{User: rehearse}, Probe: Credential{User: probe}}
		if cfg.Rehearse.Password, err = password(); err != nil {
			return LabConfig{}, err
		}
		if cfg.Probe.Password, err = password(); err != nil {
			return LabConfig{}, err
		}
	}
	for _, c := range []Credential{cfg.Rehearse, cfg.Probe} {
		ident := pgx.Identifier{c.User}.Sanitize()
		var exists bool
		if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, c.User).Scan(&exists); err != nil {
			return LabConfig{}, err
		}
		verb := "ALTER"
		if !exists {
			verb = "CREATE"
		}
		// The password is a quoted literal (random base64url, no quotes); utility statements take no parameters.
		sql := fmt.Sprintf("%s ROLE %s LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT PASSWORD '%s'",
			verb, ident, c.Password)
		if _, err := admin.Exec(ctx, sql); err != nil {
			return LabConfig{}, fmt.Errorf("lab roles: %s %s: %w", verb, c.User, err)
		}
		rows, err := admin.Query(ctx, `SELECT r.rolname FROM pg_auth_members m JOIN pg_roles r ON r.oid = m.roleid
			WHERE m.member = (SELECT oid FROM pg_roles WHERE rolname = $1)`, c.User)
		if err != nil {
			return LabConfig{}, err
		}
		member, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return LabConfig{}, err
		}
		for _, r := range append(member, dangerousRoles...) {
			if _, err := admin.Exec(ctx, fmt.Sprintf("REVOKE %s FROM %s", pgx.Identifier{r}.Sanitize(), ident)); err != nil {
				var missing bool
				_ = admin.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = $1)`, r).Scan(&missing)
				if !missing {
					return LabConfig{}, fmt.Errorf("lab roles: revoke %s from %s: %w", r, c.User, err)
				}
			}
		}
	}
	if err := writeConfig(path, cfg); err != nil {
		return LabConfig{}, err
	}
	return cfg, nil
}

func writeConfig(path string, cfg LabConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600) // an existing file keeps its mode on write
}
