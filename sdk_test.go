package platonus

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

func TestExplicitRefreshAndRotatingTokens(t *testing.T) {
	c, tr := fixtureClient(t, loginReply(),
		clientReply{status: 200, body: `{"auth_token":"updated-access","refresh_token":"updated-refresh"}`},
		clientReply{status: 200, body: `{"auth_token":"next-access"}`},
		clientReply{status: 200, body: `{"name":"Synthetic Student"}`})
	loginFixture(t, c)
	for range 2 {
		if err := c.Refresh(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.GetProfile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if tr.requests[1].headers.Get("Authorization") != "Bearer renew" ||
		tr.requests[2].headers.Get("Authorization") != "Bearer updated-refresh" ||
		tr.requests[3].headers.Get("Token") != "next-access" {
		t.Fatal("refresh did not keep each token in its required header")
	}
	for _, request := range tr.requests[1:3] {
		if request.method != "POST" || request.path != authPath+"/refresh" || request.body != "{}" || request.query != "" || request.getBody {
			t.Fatal("refresh wire contract changed")
		}
	}
}

func TestRefreshRequiresActiveSession(t *testing.T) {
	c, tr := fixtureClient(t)
	errorCode(t, c.Refresh(context.Background()), "not_authenticated")
	if len(tr.requests) != 0 {
		t.Fatal("unauthenticated refresh made a request")
	}
	c.Close()
	errorCode(t, c.Refresh(context.Background()), "client_closed")
}

func TestParallelClientsKeepIndependentSessions(t *testing.T) {
	clients := make([]*Client, 2)
	transports := make([]*fixtureTransport, 2)
	for i, token := range []string{"session-alpha", "session-beta"} {
		clients[i], transports[i] = fixtureClient(t,
			clientReply{status: 200, body: `{"auth_token":"` + token + `"}`},
			clientReply{status: 200, body: `{"name":"Synthetic Student"}`})
	}
	var wg sync.WaitGroup
	for _, client := range clients {
		wg.Add(1)
		go func(c *Client) {
			defer wg.Done()
			if err := c.Login(context.Background(), "fixture-user", "fixture-password"); err != nil {
				t.Error(err)
				return
			}
			if _, err := c.GetProfile(context.Background()); err != nil {
				t.Error(err)
			}
		}(client)
	}
	wg.Wait()
	for i, token := range []string{"session-alpha", "session-beta"} {
		if len(transports[i].requests) != 2 || transports[i].requests[1].headers.Get("Token") != token {
			t.Fatal("session leaked between clients")
		}
	}
}

func syntheticCA(t *testing.T) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(77), Subject: pkix.Name{CommonName: "Synthetic standalone SDK test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), parsed.RawSubject
}

func TestExplicitCertificateBundleAndSafeFailure(t *testing.T) {
	certificate, subject := syntheticCA(t)
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, certificate, 0600); err != nil {
		t.Fatal(err)
	}
	pool, err := trustedRoots(path)
	if err != nil || len(pool.Subjects()) != 1 || !bytes.Equal(pool.Subjects()[0], subject) {
		t.Fatal("explicit trust bundle was not used")
	}
	if _, err = trustedRoots(filepath.Join(t.TempDir(), "missing.pem")); err == nil {
		t.Fatal("missing explicit trust bundle fell back silently")
	}
	if err = os.WriteFile(path, []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = trustedRoots(path); err == nil {
		t.Fatal("invalid explicit trust bundle was accepted")
	}
	config := ClientConfig{Origin: "https://university.test", MiniappOrigin: "https://miniapp.test", CAFile: "relative.pem"}
	if ValidateClientConfig(config) == nil {
		t.Fatal("relative CAFile was accepted")
	}
}

func TestUnixDefaultRootsIgnoreCertificateEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("these platforms use their native system store")
	}
	certificate, subject := syntheticCA(t)
	path := filepath.Join(t.TempDir(), "environment-ca.pem")
	if err := os.WriteFile(path, certificate, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", path)
	t.Setenv("SSL_CERT_DIR", t.TempDir())
	pool, err := platformRoots()
	if err != nil || pool == nil {
		t.Fatal("system CA bundle unavailable")
	}
	for _, got := range pool.Subjects() {
		if bytes.Equal(got, subject) {
			t.Fatal("certificate environment replaced system trust")
		}
	}
}
