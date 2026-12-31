package service

import (
	"crypto/sha256"
	"crypto/subtle"
	"strings"
)

// AuthenticateMaster reports whether the Authorization header carries the master token as a bearer token: the
// empty reason when it does, otherwise why not.
func (s *Service) AuthenticateMaster(authorization string) Reason {
	scheme, token, ok := strings.Cut(strings.TrimSpace(authorization), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ReasonMalformed
	}
	// INV IAM-2: the token is compared through digests of equal length, in constant time.
	got := sha256.Sum256([]byte(strings.TrimSpace(token)))
	want := sha256.Sum256([]byte(s.opts.MasterToken))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
		return ReasonBadSignature
	}
	return ReasonNone
}
