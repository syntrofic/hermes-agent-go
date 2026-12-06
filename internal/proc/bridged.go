package proc

import (
	"crypto/sha256"
	"encoding/hex"
)

// bridgedDigest is gateway.bridged_env.bridged_env_digest.
func bridgedDigest(v string) string {
	s := sha256.Sum256([]byte(v))
	return "sha256:" + hex.EncodeToString(s[:])
}
