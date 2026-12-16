package web

import (
	"bytes"
	"os"
	"path/filepath"
)

// Removing a feature EdgeTAK installed (XMPP chat, Mumble voice, ZeroTier):
// EdgeTAK deletes its own settings and files, and the feature's root helper
// uninstalls the system packages and closes the ports it opened.

// helperCan reports whether an installer helper takes a request: helpers
// mark each later addition with a "# edgetak-helper: <request>" line, so an
// older one (until the installer runs again) is never sent what it can't do.
func helperCan(path, request string) bool {
	b, err := os.ReadFile(path)
	return err == nil && bytes.Contains(b, []byte("# edgetak-helper: "+request))
}

// removePackages asks a feature's helper to uninstall its packages. It
// returns "removing", or why it didn't: "manual" (EdgeTAK doesn't install
// the feature here, so it doesn't uninstall it either), "update" (the
// helper is older than removing) or "error".
func (s *Server) removePackages(dir, helper string, canInstall func() (bool, string)) string {
	if ok, _ := canInstall(); !ok {
		return "manual"
	}
	if !helperCan(helper, "remove") {
		return "update"
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		s.Log.Warn("can't ask the helper to uninstall", "helper", helper, "err", err)
		return "error"
	}
	if err := os.WriteFile(filepath.Join(dir, "request"), []byte("remove\n"), 0o640); err != nil {
		s.Log.Warn("can't ask the helper to uninstall", "helper", helper, "err", err)
		return "error"
	}
	return "removing"
}
