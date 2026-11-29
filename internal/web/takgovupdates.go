package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/apps"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// Plugin updates from tak.gov (Dashboard): with a tak.gov account linked,
// EdgeTAK compares the update server's APKs with what tak.gov lists, once a
// day and when an admin presses Check now. By default each plugin is
// compared with tak.gov's list for the ATAK version it was built for (APKs
// that don't say, with the product and version last browsed on Plugins).
// With an ATAK version chosen, every APK is compared with that version's
// list, and a plugin built for another ATAK version is offered tak.gov's
// build for the chosen one.

const pluginUpdateCheckEvery = 24 * time.Hour

var takGovVersionRE = regexp.MustCompile(`^\d{1,3}(\.\d{1,4}){1,3}$`)

type pluginUpdateState struct {
	mu      sync.Mutex
	running bool
	checked time.Time
	err     string
	updates []pluginUpdate
	lists   []checkedList
}

// checkedList is one tak.gov list a check read: how many plugins tak.gov
// lists there, and how many of the update server's APKs were compared.
type checkedList struct {
	Product  string `json:"product"`
	Version  string `json:"product_version"`
	Listed   int    `json:"listed"`
	Compared int    `json:"compared"`
	Failed   bool   `json:"failed,omitempty"`
}

// pluginUpdate is a newer version of an installed APK on tak.gov.
type pluginUpdate struct {
	Name      string `json:"name"`
	Package   string `json:"package"`
	Installed string `json:"installed_version"`
	BuiltFor  string `json:"installed_atak,omitempty"` // what the installed APK is built for (CIV 5.4.0), when not the one checked
	AppID     string `json:"app_id"`                   // the installed APK, for its icon
	HasIcon   bool   `json:"has_icon"`
	Version   string `json:"version"`
	Product   string `json:"product"`
	ATAK      string `json:"product_version"`
	APKURL    string `json:"apk_url"`
	APKHash   string `json:"apk_hash,omitempty"`
	IconURL   string `json:"icon_url,omitempty"`
}

// takGovTarget is the tak.gov product and ATAK version an APK is checked
// against: the chosen one, else the one it was built for.
func takGovTarget(a store.App, link store.TakGovLink, fallback string) (product, version string) {
	if link.UpdateVersion != "" {
		return firstNonEmpty(link.UpdateProduct, "ATAK-CIV"), link.UpdateVersion
	}
	if p, v := builtFor(a); v != "" {
		return firstNonEmpty(p, link.Product, "ATAK-CIV"), v
	}
	return firstNonEmpty(link.Product, "ATAK-CIV"), firstNonEmpty(link.Version, fallback)
}

// builtFor is the product (when it says) and ATAK version a plugin
// declares, from com.atakmap.app@5.4.0.CIV.
func builtFor(a store.App) (product, version string) {
	_, v, ok := strings.Cut(a.PluginAPI, "@")
	if !ok || v == "" {
		return "", ""
	}
	switch {
	case strings.HasSuffix(v, ".MIL"):
		product = "ATAK-MIL"
	case strings.HasSuffix(v, ".CIV"):
		product = "ATAK-CIV"
	case strings.HasSuffix(v, ".GOV"):
		product = "ATAK-GOV"
	}
	for _, suf := range []string{".CIV", ".MIL", ".GOV"} {
		v = strings.TrimSuffix(v, suf)
	}
	return product, v
}

// forOther reports whether a is a plugin built for another ATAK version,
// or another product, than the one checked.
func forOther(a store.App, product, version string) bool {
	p, v := builtFor(a)
	return v != "" && (apps.CompareVersions(v, version) != 0 || (p != "" && p != product))
}

// builtForText is what a plugin is built for, as "CIV 5.4.0".
func builtForText(a store.App) string {
	p, v := builtFor(a)
	return strings.TrimSpace(strings.TrimPrefix(p, "ATAK-") + " " + v)
}

// takGovNewer reports whether tak.gov's p is newer than the installed a:
// by version code when both have one, else by version name.
func takGovNewer(p takGovPlugin, a store.App) bool {
	var code int64
	switch r := p.Revision.(type) {
	case float64:
		code = int64(r)
	case string:
		code, _ = strconv.ParseInt(strings.TrimSpace(r), 10, 64)
	}
	if code > 0 && a.VersionCode > 0 {
		return code > a.VersionCode
	}
	return p.Version != "" && apps.CompareVersions(p.Version, a.Version) > 0
}

// installedSet is the update server's APKs by package and version, and by hash.
func (s *Server) installedSet() map[string]bool {
	have := map[string]bool{}
	for _, a := range s.Store.Apps() {
		have[a.Package+"\x00"+a.Version] = true
		have["sha\x00"+a.SHA256] = true
	}
	return have
}

// installedIn reports whether tak.gov's build is on the update server: by
// its hash when tak.gov lists one (a MIL and a CIV build can share a
// version), else by package and version.
func installedIn(have map[string]bool, pkg, version, hash string) bool {
	if hash = strings.ToLower(strings.TrimSpace(hash)); len(hash) == 64 {
		return have["sha\x00"+hash]
	}
	return have[pkg+"\x00"+version]
}

// checkPluginUpdates asks tak.gov for the plugin lists the installed APKs
// belong to and records which have newer versions there.
func (s *Server) checkPluginUpdates(ctx context.Context) error {
	link := s.Store.TakGov()
	if link.RefreshToken == "" {
		s.pluginUpd.mu.Lock()
		s.pluginUpd.updates, s.pluginUpd.lists, s.pluginUpd.err, s.pluginUpd.checked = nil, nil, "", time.Time{}
		s.pluginUpd.mu.Unlock()
		return nil
	}
	s.pluginUpd.mu.Lock()
	if s.pluginUpd.running {
		s.pluginUpd.mu.Unlock()
		return nil
	}
	s.pluginUpd.running = true
	s.pluginUpd.mu.Unlock()
	defer func() {
		s.pluginUpd.mu.Lock()
		s.pluginUpd.running = false
		s.pluginUpd.mu.Unlock()
	}()

	// The newest installed APK of each package, grouped by tak.gov list;
	// with a version chosen, one built for it beats a newer one that isn't.
	fallback := s.takGovDefaultVersion()
	type target struct{ product, version string }
	newest := map[target]map[string]store.App{}
	for _, a := range s.Store.Apps() {
		p, v := takGovTarget(a, link, fallback)
		t := target{p, v}
		if newest[t] == nil {
			newest[t] = map[string]store.App{}
		}
		cur, ok := newest[t][a.Package]
		better := !ok || a.VersionCode > cur.VersionCode || (a.VersionCode == cur.VersionCode && apps.CompareVersions(a.Version, cur.Version) > 0)
		if ok && link.UpdateVersion != "" && forOther(a, p, v) != forOther(cur, p, v) {
			better = !forOther(a, p, v)
		}
		if better {
			newest[t][a.Package] = a
		}
	}
	have := s.installedSet()
	var updates []pluginUpdate
	var errs []string
	var lists []checkedList
	for t, installed := range newest {
		cl := checkedList{Product: t.product, Version: t.version, Compared: len(installed), Failed: true}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		q := url.Values{"product": {t.product}, "product_version": {t.version}}
		resp, err := s.takGovGet(s.takGovAPI() + "/software/v1/plugins?" + q.Encode())
		if err != nil {
			errs = append(errs, err.Error())
			lists = append(lists, cl)
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			var e struct {
				Description string `json:"error_description"`
			}
			json.Unmarshal(b, &e)
			errs = append(errs, fmt.Sprintf("tak.gov (%s %s): %s", t.product, t.version, firstNonEmpty(e.Description, resp.Status)))
			lists = append(lists, cl)
			continue
		}
		list, err := decodeTakGovPlugins(b)
		if err != nil {
			errs = append(errs, "tak.gov sent a plugin list EdgeTAK can't read")
			lists = append(lists, cl)
			continue
		}
		cl.Listed, cl.Failed = len(list), false
		lists = append(lists, cl)
		best := map[string]takGovPlugin{} // tak.gov may list several versions
		for _, p := range list {
			a, ok := installed[p.Package]
			if !ok || p.APKURL == "" {
				continue
			}
			// A plugin built for another ATAK version than the chosen one
			// is offered tak.gov's build for it, unless that's installed.
			if installedIn(have, p.Package, p.Version, p.APKHash) {
				continue
			}
			other := link.UpdateVersion != "" && forOther(a, t.product, t.version)
			if !other && !takGovNewer(p, a) {
				continue
			}
			if cur, ok := best[p.Package]; !ok || apps.CompareVersions(p.Version, cur.Version) > 0 {
				best[p.Package] = p
			}
		}
		for pkg, p := range best {
			a := installed[pkg]
			var built string
			if forOther(a, t.product, t.version) {
				built = builtForText(a)
			}
			updates = append(updates, pluginUpdate{Name: firstNonEmpty(p.Name, a.Name), Package: pkg, Installed: a.Version, BuiltFor: built,
				AppID: a.SHA256, HasIcon: a.HasIcon, Version: p.Version, Product: t.product, ATAK: t.version, APKURL: p.APKURL, APKHash: p.APKHash, IconURL: p.IconURL})
		}
	}
	sort.Slice(updates, func(i, j int) bool {
		if updates[i].Name != updates[j].Name {
			return strings.ToLower(updates[i].Name) < strings.ToLower(updates[j].Name)
		}
		return apps.CompareVersions(updates[i].ATAK, updates[j].ATAK) > 0
	})
	s.pluginUpd.mu.Lock()
	sort.Slice(lists, func(i, j int) bool {
		if lists[i].Version != lists[j].Version {
			return apps.CompareVersions(lists[i].Version, lists[j].Version) > 0
		}
		return lists[i].Product < lists[j].Product
	})
	s.pluginUpd.updates, s.pluginUpd.lists, s.pluginUpd.checked, s.pluginUpd.err = updates, lists, time.Now(), strings.Join(errs, "; ")
	s.pluginUpd.mu.Unlock()
	if len(errs) > 0 {
		s.Log.Warn("tak.gov plugin update check", "error", strings.Join(errs, "; "))
		return fmt.Errorf("%s", errs[0])
	}
	return nil
}

// pluginUpdatesView is the last check's result, without updates installed since.
func (s *Server) pluginUpdatesView() map[string]any {
	have := s.installedSet()
	link := s.Store.TakGov()
	s.pluginUpd.mu.Lock()
	defer s.pluginUpd.mu.Unlock()
	out := []pluginUpdate{}
	for _, u := range s.pluginUpd.updates {
		if !installedIn(have, u.Package, u.Version, u.APKHash) {
			out = append(out, u)
		}
	}
	lists := s.pluginUpd.lists
	if lists == nil {
		lists = []checkedList{}
	}
	v := map[string]any{"linked": link.RefreshToken != "", "updates": out, "checking": s.pluginUpd.running, "lists": lists,
		"product": firstNonEmpty(link.UpdateProduct, link.Product, "ATAK-CIV"), "product_version": link.UpdateVersion}
	if !s.pluginUpd.checked.IsZero() {
		v["checked"] = s.pluginUpd.checked
	}
	if s.pluginUpd.err != "" {
		v["error"] = s.pluginUpd.err
	}
	return v
}

func (s *Server) pluginUpdateRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/takgov/updates", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.pluginUpdatesView())
	}))

	// Which ATAK version to check against ("" = each plugin's own), then check.
	mux.HandleFunc("PUT /admin/api/takgov/updates/settings", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		var req struct {
			Product string `json:"product"`
			Version string `json:"product_version"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid request")
			return
		}
		req.Version = strings.TrimSpace(req.Version)
		if req.Version != "" && !takGovVersionRE.MatchString(req.Version) {
			jsonError(w, http.StatusBadRequest, "the ATAK version is like 5.6.0")
			return
		}
		switch req.Product {
		case "ATAK-CIV", "ATAK-MIL", "ATAK-GOV":
		case "":
			req.Product = "ATAK-CIV"
		default:
			jsonError(w, http.StatusBadRequest, "product is ATAK-CIV, ATAK-MIL or ATAK-GOV")
			return
		}
		if err := s.Store.UpdateTakGov(func(t *store.TakGovLink) { t.UpdateProduct, t.UpdateVersion = req.Product, req.Version }); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		s.checkPluginUpdates(ctx) // errors are in the view
		writeJSON(w, http.StatusOK, s.pluginUpdatesView())
	}))

	mux.HandleFunc("POST /admin/api/takgov/updates/check", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		s.checkPluginUpdates(ctx)
		writeJSON(w, http.StatusOK, s.pluginUpdatesView())
	}))
}
