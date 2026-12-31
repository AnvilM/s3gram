// Package health implements the `healthcheck` sub-command of the binary: it
// performs GET /healthz on the HTTP listener and reports the result as a
// process exit code (0 = healthy, 1 = unhealthy).
package health

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"s3gram/internal/platform/listen"
)

// IsCommand reports whether the process was started as `<binary> healthcheck`.
func IsCommand(args []string) bool {
	return len(args) > 1 && args[1] == "healthcheck"
}

// Run calls /healthz and returns the exit code.
func Run() int {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + listen.HTTPAddr + "/healthz")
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
