package vault

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// StoreFor returns the encrypted vault belonging to one absolute profile.
func StoreFor(profile string) *Store {
	if profile == "" {
		profile = DirParent()
	}
	return &Store{base: filepath.Join(ProfileHome(profile), "vault"), chain: systemChain{}}
}

// GetMeta returns metadata only. It never includes the encrypted payload.
func (s *Store) GetMeta(id string) (map[string]any, error) {
	var out map[string]any
	err := s.locked(func() error {
		items, err := s.readAll()
		if err != nil {
			return err
		}
		for _, rec := range items {
			if str(rec["id"]) == id {
				out = metaDict(rec)
				return nil
			}
		}
		return nil
	})
	return out, err
}

// ResolveSecret decrypts one payload for server-side browser fill. Callers must
// never put these values in a model-facing result, log, or error.
func (s *Store) ResolveSecret(id string) (map[string]string, error) {
	out := map[string]string{}
	err := s.locked(func() error {
		items, err := s.readAll()
		if err != nil {
			return err
		}
		for _, rec := range items {
			if str(rec["id"]) != id {
				continue
			}
			secret, _ := rec["secret"].(map[string]any)
			for key, value := range secret {
				out[key] = str(value)
			}
			return nil
		}
		return errors.New("no vault item with handle '" + id + "'")
	})
	if err != nil {
		clear(out)
		return nil, err
	}
	return out, nil
}

// TOTPNow implements RFC 6238 for the canonical seed stored by AddItem.
func TOTPNow(seed string, at time.Time) (string, error) {
	digits, period, algo := 6, 30, "sha1"
	if parts := strings.Split(seed, "|"); len(parts) > 1 {
		if len(parts) != 4 {
			return "", errors.New("invalid authenticator key")
		}
		seed = parts[0]
		digits, _ = strconv.Atoi(parts[1])
		period, _ = strconv.Atoi(parts[2])
		switch strings.ToUpper(parts[3]) {
		case "SHA1":
			algo = "sha1"
		case "SHA256":
			algo = "sha256"
		case "SHA512":
			algo = "sha512"
		default:
			return "", errors.New("unsupported authenticator algorithm")
		}
	}
	if digits < 6 || digits > 8 || period <= 0 {
		return "", errors.New("invalid authenticator parameters")
	}
	key, err := base32Decode(seed)
	if err != nil {
		return "", errors.New("authenticator key must be a base32 secret")
	}
	defer clear(key)
	var newHash func() hash.Hash
	switch algo {
	case "sha256":
		newHash = sha256.New
	case "sha512":
		newHash = sha512.New
	default:
		newHash = sha1.New
	}
	mac := hmac.New(newHash, key)
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(at.Unix()/int64(period)))
	_, _ = mac.Write(counter[:])
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 0x0f
	value := binary.BigEndian.Uint32(digest[offset:offset+4]) & 0x7fffffff
	modulus := uint32(1)
	for i := 0; i < digits; i++ {
		modulus *= 10
	}
	return fmt.Sprintf("%0*d", digits, value%modulus), nil
}

var base32Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

func base32Decode(seed string) ([]byte, error) {
	seed = strings.TrimRight(strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(seed, " ", ""), "-", "")), "=")
	if seed == "" {
		return nil, errors.New("empty authenticator key")
	}
	out := make([]byte, 0, len(seed)*5/8)
	var buffer uint64
	bits := 0
	for _, r := range seed {
		value := strings.IndexRune(base32Alphabet, r)
		if value < 0 {
			return nil, errors.New("invalid base32 authenticator key")
		}
		buffer = (buffer << 5) | uint64(value)
		bits += 5
		if bits >= 8 {
			bits -= 8
			out = append(out, byte(buffer>>bits))
			buffer &= (1 << bits) - 1
		}
	}
	return out, nil
}
