package federation

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

func TestDeliveryGroups(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"Cyan", "Red", "Ops"} {
		if _, err := st.CreateGroup(g, ""); err != nil {
			t.Fatal(err)
		}
	}
	m := &Manager{cfg: Config{Store: st, AnonGroup: "__ANON__"}}
	f := store.Federate{InboundGroups: []string{"Cyan"}, MapRemoteGroups: true}
	got := m.deliveryGroups(f, []string{"Ops", "__ANON__", "Nonexistent"})
	if !slices.Equal(got, []string{"Cyan", "Ops"}) {
		t.Errorf("mapped groups = %v, want Cyan and Ops (not the anonymous group or unknown ones)", got)
	}
	f.MapRemoteGroups = false
	if got := m.deliveryGroups(f, []string{"Ops"}); !slices.Equal(got, []string{"Cyan"}) {
		t.Errorf("without mapping = %v", got)
	}
}

func TestPendingBounded(t *testing.T) {
	m := &Manager{cfg: Config{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}, pending: map[string]Pending{}}
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for i := range maxPending + 20 {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: fmt.Sprint("peer", i)},
			NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour)}
		der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
		cert, _ := x509.ParseCertificate(der)
		m.recordPending(cert, "203.0.113.1:1")
	}
	if len(m.pending) != maxPending {
		t.Errorf("pending = %d, want %d", len(m.pending), maxPending)
	}
}
