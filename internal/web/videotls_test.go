package web

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/config"
	"github.com/brandongotak/EdgeTAK/internal/pki"
	"github.com/brandongotak/EdgeTAK/internal/publiccert"
)

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// TestVideoTLS: EdgeTAK writes a certificate MediaMTX can load and turns on
// RTSPS and RTMPS, and leaves off a port another program holds.
func TestVideoTLS(t *testing.T) {
	s := guardServer(t)
	dir := t.TempDir()
	ca, err := pki.Load(filepath.Join(dir, "certs"), "EdgeTAK", "test", []string{"127.0.0.1"}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.CA = ca
	s.PackageDir = filepath.Join(dir, "packages")
	rtsps := freePort(t)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	s.Cfg.Video = config.Video{Enabled: true, BindHost: "127.0.0.1", RTSPSPort: rtsps, RTMPSPort: taken.Addr().(*net.TCPAddr).Port}

	s.decideVideoTLS()
	gotRTSPS, gotRTMPS, source, _ := s.videoTLSInfo()
	if gotRTSPS != rtsps || gotRTMPS != 0 || source != "edgetak" {
		t.Fatalf("rtsps %d rtmps %d source %q", gotRTSPS, gotRTMPS, source)
	}
	tlsDir := s.videoTLSDir()
	if _, err := tls.LoadX509KeyPair(filepath.Join(tlsDir, "server.crt"), filepath.Join(tlsDir, "server.key")); err != nil {
		t.Fatalf("written certificate doesn't load: %v", err)
	}
	conf := s.mediamtxTLSConfig(func(p int) string { return "127.0.0.1:" + strconv.Itoa(p) })
	for _, want := range []string{`rtspEncryption: "optional"`, "rtspsAddress: 127.0.0.1:" + strconv.Itoa(rtsps), "rtspServerCert: '", `rtmpEncryption: "no"`} {
		if !strings.Contains(conf, want) {
			t.Errorf("config lacks %q:\n%s", want, conf)
		}
	}
	// Unchanged certificate: not rewritten (MediaMTX reloads on change).
	fi1, _ := os.Stat(filepath.Join(tlsDir, "server.crt"))
	time.Sleep(20 * time.Millisecond)
	if err := s.writeVideoCert(); err != nil {
		t.Fatal(err)
	}
	if fi2, _ := os.Stat(filepath.Join(tlsDir, "server.crt")); !fi2.ModTime().Equal(fi1.ModTime()) {
		t.Error("unchanged certificate rewritten")
	}
	// Turned off with -1.
	s.Cfg.Video.RTSPSPort, s.Cfg.Video.RTMPSPort = -1, -1
	s.decideVideoTLS()
	if a, b, _, _ := s.videoTLSInfo(); a != 0 || b != 0 {
		t.Errorf("off: %d %d", a, b)
	}
}

// TestVideoTLSPublicCert: a public certificate is preferred, and the
// encrypted addresses use its name when the public host is an address.
func TestVideoTLSPublicCert(t *testing.T) {
	s := guardServer(t)
	dir := t.TempDir()
	ca, err := pki.Load(filepath.Join(dir, "certs"), "EdgeTAK", "test", []string{"127.0.0.1"}, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s.CA = ca
	s.PackageDir = filepath.Join(dir, "packages")
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "video.example.com"},
		DNSNames: []string{"*.example.com", "video.example.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	kder, _ := x509.MarshalPKCS8PrivateKey(key)
	certFile, keyFile := filepath.Join(dir, "pub.crt"), filepath.Join(dir, "pub.key")
	os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
	os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kder}), 0o600)
	pub, err := publiccert.New(config.PublicCert{Mode: "files", CertFile: certFile, KeyFile: keyFile, Domains: []string{"video.example.com"}}, dir, &ca.ServerCert, s.Log)
	if err != nil {
		t.Fatal(err)
	}
	s.Public = pub
	s.Cfg.PublicHost = "203.0.113.9"
	s.Cfg.Video = config.Video{Enabled: true, BindHost: "127.0.0.1", RTSPSPort: freePort(t), RTMPSPort: -1}
	s.decideVideoTLS()
	if _, _, source, _ := s.videoTLSInfo(); source != "public" {
		t.Fatalf("source %q", source)
	}
	pair, err := tls.LoadX509KeyPair(filepath.Join(s.videoTLSDir(), "server.crt"), filepath.Join(s.videoTLSDir(), "server.key"))
	if err != nil {
		t.Fatal(err)
	}
	if leaf, _ := x509.ParseCertificate(pair.Certificate[0]); leaf.Subject.CommonName != "video.example.com" {
		t.Errorf("wrote %s", leaf.Subject.CommonName)
	}
	if h := s.videoStatus(&identity{Username: "admin", Admin: true})["tls_host"]; h != "video.example.com" {
		t.Errorf("tls_host %v", h)
	}
}
