package service

import (
	"bytes"
	"net"
	"unicode/utf8"

	"project/s3/internal/s3err"
)

// maxKeyBytes is the longest object key.
const maxKeyBytes = 1024

// reservedBucket is the bucket name that the health endpoint owns.
const reservedBucket = "healthz"

// validateBucketName checks the rules for a name that may be created.
func validateBucketName(name string) error {
	invalid := s3err.New(s3err.InvalidBucketName, "The specified bucket is not valid.")
	// INV OBJ-8: the bucket name healthz is reserved for the health endpoint.
	if name == reservedBucket {
		return invalid
	}
	if len(name) < 3 || len(name) > 63 {
		return invalid
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return invalid
		}
	}
	if !isAlnum(name[0]) || !isAlnum(name[len(name)-1]) {
		return invalid
	}
	if net.ParseIP(name) != nil {
		return invalid
	}
	return nil
}

func isAlnum(c byte) bool { return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' }

// validateKey checks the rules for an object key: valid UTF-8, 1 to 1024 bytes, no NUL.
func validateKey(key []byte) error {
	// INV OBJ-4: keys are valid UTF-8, at most 1024 bytes, without NUL.
	if len(key) > maxKeyBytes {
		return s3err.New(s3err.KeyTooLongError, "Your key is too long.")
	}
	if len(key) == 0 || !utf8.Valid(key) || bytes.IndexByte(key, 0) >= 0 {
		return s3err.New(s3err.InvalidArgument, "The object key must be valid UTF-8 of 1 to 1024 bytes without NUL.")
	}
	return nil
}
