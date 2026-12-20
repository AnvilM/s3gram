package service

import (
	"crypto/sha256"
	"crypto/subtle"
	"strings"
)

// AuthenticateMaster reports whether the Authorization header carries the master token as a bearer token.
func (s *Service) AuthenticateMaster(authorization string) bool {
	scheme, token, ok := strings.Cut(strings.TrimSpace(authorization), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	// INV IAM-2: the token is compared through digests of equal length, in constant time.
	got := sha256.Sum256([]byte(strings.TrimSpace(token)))
	want := sha256.Sum256([]byte(s.opts.MasterToken))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}
