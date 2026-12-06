package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"io"
)

func randReader() io.Reader { return rand.Reader }

func sha256Sum(b []byte) [32]byte { return sha256.Sum256(b) }
