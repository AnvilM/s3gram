// Package health implements the `healthcheck` sub-command of every service
// binary: it performs GET http://127.0.0.1:<port>/healthz and reports the result
// as a process exit code (0 = healthy, 1 = unhealthy).
package health

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"project/blobstore/internal/platform/envcfg"
)

// IsCommand reports whether the process was started as `<binary> healthcheck`.
func IsCommand(args []string) bool {
	return len(args) > 1 && args[1] == "healthcheck"
}

// Run reads the listen address from the environment variable listenAddrEnv
// (e.g. "BLOBSTORE_LISTEN_ADDR"), calls /healthz on the loopback interface and
// returns the exit code.
func Run(listenAddrEnv string) int {
	r := envcfg.New()
	addr := r.String(listenAddrEnv)
	if err := r.Err(); err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		fmt.Fprintf(os.Stderr, "healthcheck: invalid %s %q\n", listenAddrEnv, addr)
		return 1
	}
	url := "http://" + net.JoinHostPort("127.0.0.1", port) + "/healthz"

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck: unexpected status %d\n", resp.StatusCode)
		return 1
	}
	return 0
}
