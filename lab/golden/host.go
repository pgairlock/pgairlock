package golden

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// DefaultDSN is the local lab Postgres.
const DefaultDSN = "postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable"

// DefaultLabPort is the port of the local lab Postgres.
const DefaultLabPort uint16 = 55432

// LabPortEnv overrides the allowed lab port (for example, a CI service on 5432).
const LabPortEnv = "PGAIRLOCK_LAB_PORT"

// LabPort resolves the allowed lab port: an explicit flag value (> 0) wins,
// then $PGAIRLOCK_LAB_PORT, then DefaultLabPort.
func LabPort(flagValue int) (uint16, error) {
	if flagValue > 0 {
		if flagValue > 65535 {
			return 0, fmt.Errorf("lab port %d out of range", flagValue)
		}
		return uint16(flagValue), nil
	}
	if v := os.Getenv(LabPortEnv); v != "" {
		p, err := strconv.ParseUint(v, 10, 16)
		if err != nil || p == 0 {
			return 0, fmt.Errorf("invalid %s=%q", LabPortEnv, v)
		}
		return uint16(p), nil
	}
	return DefaultLabPort, nil
}

// CheckLabConfig validates a parsed config before any connection is made: the
// database must be the maintenance database postgres, and the primary endpoint
// and every fallback endpoint must be 127.0.0.1 or localhost on the allowed port.
func CheckLabConfig(cfg *pgx.ConnConfig, port uint16) error {
	if cfg.Database != "postgres" {
		return fmt.Errorf("refusing database %q: lab tools connect to the maintenance database postgres", cfg.Database)
	}
	if err := checkEndpoint(cfg.Host, cfg.Port, port); err != nil {
		return err
	}
	for _, fb := range cfg.Fallbacks {
		if err := checkEndpoint(fb.Host, fb.Port, port); err != nil {
			return fmt.Errorf("fallback endpoint: %w", err)
		}
	}
	return nil
}

// LabConnectTimeout bounds a lab connect when the DSN sets no connect_timeout,
// so a lab that accepts the TCP connection and never answers cannot block the
// caller (a variable for tests).
var LabConnectTimeout = 10 * time.Second

// ConnectLab parses dsn, validates it with CheckLabConfig against
// LabPort(portFlag) and only then connects, within the DSN's connect_timeout
// or LabConnectTimeout.
func ConnectLab(ctx context.Context, dsn string, portFlag int) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	port, err := LabPort(portFlag)
	if err != nil {
		return nil, err
	}
	if err := CheckLabConfig(cfg, port); err != nil {
		return nil, err
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = LabConnectTimeout
	}
	return pgx.ConnectConfig(ctx, cfg)
}

func checkEndpoint(host string, got, want uint16) error {
	if host != "127.0.0.1" && host != "localhost" {
		return fmt.Errorf("refusing host %q: lab tools only connect to 127.0.0.1 or localhost", host)
	}
	if got != want {
		return fmt.Errorf("refusing port %d: the lab port is %d (override with -lab-port or %s)", got, want, LabPortEnv)
	}
	return nil
}
