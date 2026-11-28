package golden

import (
	"fmt"
	"net"
)

// DefaultDSN is the local lab Postgres.
const DefaultDSN = "postgres://postgres:lab@127.0.0.1:55432/postgres?sslmode=disable"

// CheckLabHost refuses any host that is not loopback: lab tools only ever
// talk to the local lab database.
func CheckLabHost(host string) error {
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("refusing non-loopback host %q: lab tools only connect to the local lab database", host)
}
