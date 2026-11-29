package web

import (
	"testing"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

// TestTakGovTarget covers which tak.gov list an APK is checked against.
func TestTakGovTarget(t *testing.T) {
	mil := store.App{PluginAPI: "com.atakmap.app@5.4.0.MIL"}
	app := store.App{}
	auto := store.TakGovLink{Product: "ATAK-CIV", Version: "5.6.0"}
	chosen := store.TakGovLink{Product: "ATAK-CIV", Version: "5.6.0", UpdateProduct: "ATAK-GOV", UpdateVersion: "5.9.0"}
	for _, c := range []struct {
		a          store.App
		link       store.TakGovLink
		prod, ver  string
		otherBuild bool
	}{
		{mil, auto, "ATAK-MIL", "5.4.0", false},
		{app, auto, "ATAK-CIV", "5.6.0", false},
		{mil, chosen, "ATAK-GOV", "5.9.0", true},
		{app, chosen, "ATAK-GOV", "5.9.0", false},
		// A CIV plugin for the chosen version, checked against MIL: another product's build.
		{store.App{PluginAPI: "com.atakmap.app@5.9.0.CIV"}, chosen, "ATAK-GOV", "5.9.0", true},
		{store.App{PluginAPI: "com.atakmap.app@5.9.0.GOV"}, chosen, "ATAK-GOV", "5.9.0", false},
	} {
		p, v := takGovTarget(c.a, c.link, "5.5.0")
		if p != c.prod || v != c.ver || forOther(c.a, p, v) != c.otherBuild {
			t.Errorf("%q with %+v = %s %s %v", c.a.PluginAPI, c.link, p, v, forOther(c.a, p, v))
		}
	}
}
