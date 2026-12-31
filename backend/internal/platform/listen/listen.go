// Package listen holds the addresses of the HTTP servers of the application.
//
// Both are loopback addresses: the application trusts the X-Owner-Id header, so only the nginx of the same
// container may reach it.
package listen

const (
	// HTTPAddr serves the health, auth and management routes.
	HTTPAddr = "127.0.0.1:9000"
	// S3Addr serves the S3 protocol.
	S3Addr = "127.0.0.1:9001"
)
