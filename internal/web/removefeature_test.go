package web

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/brandongotak/EdgeTAK/internal/store"
	"github.com/brandongotak/EdgeTAK/internal/xmpp"
)

// dirNames lists a directory's entries.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// fillDir puts a request file (the helper's) and some of a feature's files
// in dir.
func fillDir(t *testing.T, dir string) {
	t.Helper()
	for _, f := range []string{"request", "state.json", "data/history.db", "certs/server.key"} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0o750)
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHelperCan(t *testing.T) {
	dir := t.TempDir()
	old, cur := filepath.Join(dir, "old.sh"), filepath.Join(dir, "new.sh")
	os.WriteFile(old, []byte("#!/bin/sh\nfirewall-cmd --remove-port=1/tcp\n"), 0o755)
	os.WriteFile(cur, []byte("#!/bin/sh\n# edgetak-helper: remove (EdgeTAK checks for this line)\n"), 0o755)
	if helperCan(old, "remove") || !helperCan(cur, "remove") || helperCan(filepath.Join(dir, "none.sh"), "remove") {
		t.Error("helperCan")
	}
}

func TestXMPPRemove(t *testing.T) {
	s := guardServer(t)
	s.XMPP = &xmpp.Manager{Dir: t.TempDir(), Log: s.Log}
	s.Store.UpdateXMPP(func(x *store.XMPPSettings) error {
		x.Enabled, x.Secret, x.Port = true, "xmpp-secret", 5223
		x.Rooms = []store.XMPPRoom{{Node: "ops", Name: "Ops"}}
		return nil
	})
	fillDir(t, s.XMPP.Dir)
	pkgs, err := s.xmppRemove()
	if err != nil {
		t.Fatal(err)
	}
	// Tests don't run where EdgeTAK installs Prosody (no helper).
	if pkgs != "manual" {
		t.Errorf("packages: %q", pkgs)
	}
	if names := dirNames(t, s.XMPP.Dir); !slices.Equal(names, []string{"request"}) {
		t.Errorf("left behind: %v", names)
	}
	x := s.Store.XMPP()
	if x.Enabled || x.Port != 0 || len(x.Rooms) != 0 || x.Secret != "xmpp-secret" {
		t.Errorf("settings after removing: %+v", x)
	}
	// Off, it writes nothing more.
	if err := s.xmppApply(false); err != nil {
		t.Fatal(err)
	}
	s.xmppSync()
	if names := dirNames(t, s.XMPP.Dir); !slices.Equal(names, []string{"request"}) {
		t.Errorf("written while off: %v", names)
	}
}

func TestMumbleRemove(t *testing.T) {
	s := mumbleServer(t)
	s.Store.UpdateMumble(func(x *store.MumbleSettings) error {
		x.Guests, x.IceSecret, x.Port = true, "ice-secret", 64000
		return nil
	})
	s.mumbleSync() // user IDs, state.json
	fillDir(t, s.Mumble.Dir)
	pkgs, err := s.mumbleRemove()
	if err != nil {
		t.Fatal(err)
	}
	if pkgs != "manual" {
		t.Errorf("packages: %q", pkgs)
	}
	if names := dirNames(t, s.Mumble.Dir); !slices.Equal(names, []string{"request"}) {
		t.Errorf("left behind: %v", names)
	}
	x := s.Store.Mumble()
	if x.Enabled || x.Guests || x.Port != 0 || len(x.UserIDs) != 0 || x.Secret != "link-secret" || x.IceSecret != "ice-secret" {
		t.Errorf("settings after removing: %+v", x)
	}
	if err := s.mumbleApply(false); err != nil {
		t.Fatal(err)
	}
	s.mumbleSync()
	if names := dirNames(t, s.Mumble.Dir); !slices.Equal(names, []string{"request"}) {
		t.Errorf("written while off: %v", names)
	}
}
