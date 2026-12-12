package cli

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pets"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official v0.23.6 pets list/install network paths (scripts/oracle_suites/pets_net.json), replayed
// against a 127.0.0.1 TLS mock that serves the same routes as the Python sitecustomize patch.
func TestPetsNetMatchOfficial(t *testing.T) {
	isolatePetsTerminalEnv(t)
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "oracle", "pets_net.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleHomeCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	_ = pyval.NewMap
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			tmp := pyTempDir(t)
			h := filepath.Join(tmp, "u")
			hh := filepath.Join(h, ".hermes")
			os.MkdirAll(hh, 0o755)
			t.Setenv("HOME", h)
			t.Setenv("HERMES_HOME", hh)
			t.Setenv("TZ", "UTC")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("COLUMNS", "100")
			for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
				t.Setenv(k, "")
				os.Unsetenv(k)
			}
			for rel, text := range tc.Files {
				p := filepath.Join(hh, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				os.WriteFile(p, []byte(text), 0o644)
			}
			for rel, src := range tc.Copy {
				b, err := os.ReadFile(filepath.Join("..", "..", src))
				if err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(hh, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				os.WriteFile(p, b, 0o644)
			}
			for rel, stmts := range tc.SQL {
				p := filepath.Join(hh, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				db, err := sql.Open("sqlite", p)
				if err != nil {
					t.Fatal(err)
				}
				for _, q := range stmts {
					if _, err := db.Exec(q); err != nil {
						t.Fatal(err)
					}
				}
				db.Close()
			}
			for _, line := range tc.Setup {
				cmd := exec.Command("sh", "-c", strings.ReplaceAll(line, "<TMP>", tmp))
				cmd.Dir = hh
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + h, "HERMES_HOME=" + hh, "TZ=UTC", "LANG=C.UTF-8"}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("setup %q: %v\n%s", line, err, out)
				}
			}
			restore := installPetsMock(t, filepath.Join(hh, "mock"))
			defer restore()
			for i, st := range tc.Steps {
				os.Setenv("HERMES_HOME", hh)
				for k, v := range st.Env {
					if k == "PYTHONPATH" {
						continue // Go has no sitecustomize; the TLS mock replaces it
					}
					t.Setenv(k, v)
				}
				prev := runStdin
				runStdin = strings.NewReader(st.Stdin)
				argv := make([]string, len(st.Argv))
				for k, a := range st.Argv {
					argv[k] = strings.ReplaceAll(a, "<TMP>", tmp)
				}
				code, so, se := run(argv...)
				runStdin = prev
				so = strings.ReplaceAll(strings.ReplaceAll(so, h, "<HOME>"), tmp, "<TMP>")
				for _, pat := range tc.Scrub {
					so = regexp.MustCompile(pat).ReplaceAllString(so, "<SCRUB>")
				}
				if code != st.Exit {
					t.Errorf("step %d %v exit %d want %d\nstdout: %q\nstderr: %q", i, st.Argv, code, st.Exit, so, se)
				}
				if so != st.Stdout {
					t.Errorf("step %d %v stdout\n got: %q\nwant: %q", i, st.Argv, so, st.Stdout)
				}
				if tc.Err {
					se = strings.ReplaceAll(strings.ReplaceAll(se, h, "<HOME>"), tmp, "<TMP>")
					for _, pat := range tc.Scrub {
						se = regexp.MustCompile(pat).ReplaceAllString(se, "<SCRUB>")
					}
					if se != st.Stderr {
						t.Errorf("step %d %v stderr\n got: %q\nwant: %q", i, st.Argv, se, st.Stderr)
					}
				}
				for _, rel := range tc.Watch {
					got := oracleWatched(t, hh, rel)
					want := st.Files[rel]
					// v0.23.6 on a case-folding volume reuses the existing
					// sprite and metadata when the second request changes case.
					if tc.Name == "install_case_insensitive" && i == 1 && rel == "tree:pets" {
						a, e1 := os.Stat(filepath.Join(hh, "pets", "taro"))
						b, e2 := os.Stat(filepath.Join(hh, "pets", "TARO"))
						if e1 == nil && e2 == nil && os.SameFile(a, b) {
							want = tc.Steps[0].Files[rel]
						}
					}
					gb, _ := json.Marshal(got)
					wb, _ := json.Marshal(want)
					if string(gb) != string(wb) {
						t.Errorf("step %d %v watch %s\n got: %s\nwant: %s", i, st.Argv, rel, gb, wb)
					}
				}
			}
		})
	}
}

type mockRoute struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	File    string            `json:"file"`
	Text    string            `json:"text"`
	JSON    json.RawMessage   `json:"json"`
}

type mockRoutes struct {
	Hosts []string             `json:"hosts"`
	URLs  map[string]mockRoute `json:"urls"`
}

func installPetsMock(t *testing.T, mockDir string) func() {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(mockDir, "routes.json"))
	if err != nil {
		t.Fatal(err)
	}
	var routes mockRoutes
	if err := json.Unmarshal(raw, &routes); err != nil {
		t.Fatal(err)
	}
	hosts := map[string]bool{}
	for _, h := range routes.Hosts {
		hosts[h] = true
	}
	cert, key, pool := petsTestCert(t, routes.Hosts)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert.Raw}, PrivateKey: key}}},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("User-Agent") != "hermes-agent-petdex" {
				http.Error(w, "bad user agent", 400)
				return
			}
			u := &url.URL{Scheme: "https", Host: r.Host, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
			route, ok := routes.URLs[u.String()]
			if !ok {
				http.NotFound(w, r)
				return
			}
			status := route.Status
			if status == 0 {
				status = 200
			}
			for k, v := range route.Headers {
				w.Header().Set(k, v)
			}
			w.WriteHeader(status)
			switch {
			case route.File != "":
				b, err := os.ReadFile(filepath.Join(mockDir, route.File))
				if err != nil {
					t.Error(err)
					return
				}
				w.Write(b)
			case route.JSON != nil:
				w.Write(route.JSON)
			default:
				io.WriteString(w, route.Text)
			}
		}),
	}
	go srv.ServeTLS(ln, "", "")
	prev := pets.Net
	addr := ln.Addr().String()
	pets.Net = pets.Network{
		LookupIP: func(ctx context.Context, host string) ([]net.IP, error) {
			if hosts[host] {
				return []net.IP{net.ParseIP("93.184.216.34")}, nil
			}
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		},
		Dial: func(ctx context.Context, network, a string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(a)
			if err != nil {
				return nil, err
			}
			if hosts[host] || host == "93.184.216.34" {
				d := net.Dialer{Timeout: 5 * time.Second}
				return d.DialContext(ctx, "tcp", addr)
			}
			return nil, fmt.Errorf("dial refused for %s", a)
		},
		RootCAs: pool,
	}
	return func() {
		pets.Net = prev
		srv.Close()
		ln.Close()
	}
}

func petsTestCert(t *testing.T, hosts []string) (*x509.Certificate, *ecdsa.PrivateKey, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "pets-mock"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: append([]string{}, hosts...),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	_ = pem.EncodeToMemory // keep crypto/pem linked for clarity
	return cert, key, pool
}
