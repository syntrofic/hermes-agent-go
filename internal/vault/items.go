package vault

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
)

var PaymentFields = []string{"card_number", "cardholder_name", "exp_month", "exp_year", "cvc", "billing_postal_code"}
var AddressFields = []string{"address_line1", "address_line2", "city", "state", "postal_code", "country"}
var Required = map[string][]string{"payment": {"card_number", "exp_month", "exp_year", "cvc"}, "address": {"address_line1", "city", "postal_code", "country"}}

func NormalizeOrigin(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("origin is required")
	}
	if !strings.Contains(value, "://") {
		return "", errors.New("origin must include a scheme")
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return "", errors.New("could not parse origin")
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.Zone() != "" {
			return "", errors.New("invalid IPv6 origin")
		}
		host = "[" + serializedIPv6(ip) + "]"
	}
	if raw := u.Port(); raw != "" {
		port, err := strconv.ParseUint(raw, 10, 16)
		if err != nil {
			return "", errors.New("invalid port in origin")
		}
		if !(u.Scheme == "https" && port == 443 || u.Scheme == "http" && port == 80) {
			host += ":" + strconv.Itoa(int(port))
		}
	}
	return strings.ToLower(u.Scheme) + "://" + host, nil
}

// serializedIPv6 follows the browser URL serializer. netip.String prints
// IPv4-mapped addresses with a dotted tail, while location.origin uses hex.
func serializedIPv6(ip netip.Addr) string {
	bytes := ip.As16()
	groups := make([]int, 8)
	for i := range groups {
		groups[i] = int(binary.BigEndian.Uint16(bytes[i*2 : i*2+2]))
	}
	start, length := -1, 1
	for i := 0; i < len(groups); {
		j := i
		for j < len(groups) && groups[j] == 0 {
			j++
		}
		if j-i > length {
			start, length = i, j-i
		}
		i = max(j, i+1)
	}
	parts := make([]string, len(groups))
	for i, group := range groups {
		parts[i] = strconv.FormatInt(int64(group), 16)
	}
	if start < 0 {
		return strings.Join(parts, ":")
	}
	return strings.Join(parts[:start], ":") + "::" + strings.Join(parts[start+length:], ":")
}

var base32Seed = regexp.MustCompile(`^[A-Z2-7]+$`)

func normalizeSeed(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	digits, period, algo := 6, 30, "SHA1"
	if strings.HasPrefix(strings.ToLower(value), "otpauth://") {
		u, e := url.Parse(value)
		if e != nil || !strings.EqualFold(u.Host, "totp") {
			return "", errors.New("only otpauth://totp links are supported (counter-based HOTP is not)")
		}
		q := map[string]string{}
		for k, v := range u.Query() {
			if len(v) > 0 {
				q[strings.ToLower(k)] = v[0]
			}
		}
		value = q["secret"]
		for name, out := range map[string]*int{"digits": &digits, "period": &period} {
			if raw := q[name]; raw != "" {
				v, e := strconv.Atoi(raw)
				if e != nil {
					return "", errors.New("otpauth:// digits/period must be integers")
				}
				*out = v
			}
		}
		if a := q["algorithm"]; a != "" {
			algo = strings.ReplaceAll(strings.ToUpper(a), "-", "")
		}
		if digits < 6 || digits > 8 || period < 1 || !slices.Contains([]string{"SHA1", "SHA256", "SHA512"}, algo) {
			return "", errors.New("unsupported otpauth:// parameters (digits 6-8, period > 0, SHA1/SHA256/SHA512)")
		}
	}
	seed := strings.TrimRight(strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, value), "=")
	if !base32Seed.MatchString(seed) {
		return "", errors.New("authenticator key must be a base32 secret or an otpauth:// URI")
	}
	if digits != 6 || period != 30 || algo != "SHA1" {
		seed += fmt.Sprintf("|%d|%d|%s", digits, period, algo)
	}
	return seed, nil
}

func (s *Store) AddItem(kind, label, origin string, input map[string]any) (map[string]any, error) {
	if kind != "login" && kind != "payment" && kind != "address" {
		return nil, errors.New("unknown vault kind (expected one of ('login', 'payment', 'address'))")
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, errors.New("label is required")
	}
	secret := map[string]any{}
	rec := map[string]any{"id": "vault_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12], "kind": kind, "label": label, "origin": nil,
		"created_at": time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00"), "identifier_type": nil, "identifier": nil, "secret": secret}
	if origin != "" {
		site, err := NormalizeOrigin(origin)
		if err != nil {
			return nil, err
		}
		rec["origin"] = site
	}
	if kind == "login" {
		if origin == "" {
			return nil, errors.New("origin is required for login items")
		}
		name := strings.TrimSpace(str(input["identifier"]))
		idType := str(input["identifier_type"])
		if !slices.Contains([]string{"email", "phone", "username"}, idType) {
			return nil, errors.New("identifier_type must be one of ('email', 'phone', 'username')")
		}
		if name == "" || str(input["password"]) == "" {
			return nil, errors.New("login items require identifier and password")
		}
		rec["identifier"], rec["identifier_type"] = name, idType
		secret["password"] = input["password"]
		seed, err := normalizeSeed(str(input["otp_secret"]))
		if err != nil {
			return nil, err
		}
		if seed != "" {
			secret["otp_secret"] = seed
		}
	} else {
		fields := PaymentFields
		if kind == "address" {
			fields = AddressFields
		}
		for _, field := range fields {
			if input[field] != nil {
				value := fmt.Sprint(input[field])
				if strings.TrimSpace(value) != "" {
					secret[field] = value
				}
			}
		}
		var missing []string
		for _, field := range Required[kind] {
			if secret[field] == nil {
				missing = append(missing, field)
			}
		}
		if len(missing) > 0 {
			return nil, fmt.Errorf("%s items require %s", kind, strings.Join(missing, ", "))
		}
	}
	err := s.locked(func() error {
		items, err := s.readAll()
		if err != nil {
			return err
		}
		return s.writeAll(append(items, rec))
	})
	if err != nil {
		return nil, err
	}
	return metaDict(rec), nil
}
