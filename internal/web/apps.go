package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/apps"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// The update server: ATAK plugins and apps that devices install and update
// from ATAK (Plugins > Update Server). Admins upload APKs; devices read
// /update/product.infz over the HTTPS API with their certificate (or a
// username and password, which ATAK asks for), and device profiles point
// ATAK at it.

const (
	maxAPK  = 512 << 20
	maxIcon = 2 << 20
)

func (s *Server) appsDir() string { return filepath.Join(filepath.Dir(s.PackageDir), "apps") }

func (s *Server) apkFile(a store.App) string { return filepath.Join(s.appsDir(), a.SHA256+".apk") }

// Replaced builds stay downloadable for a while: ATAK keeps the index it
// last fetched, and asks for the build listed there until it syncs again.
const retiredFor = 7 * 24 * time.Hour

func (s *Server) retiredDir() string { return filepath.Join(s.appsDir(), "replaced") }

// retireAPK moves a replaced build's APK aside, and drops ones older than
// retiredFor.
func (s *Server) retireAPK(a store.App) {
	if os.MkdirAll(s.retiredDir(), 0o750) != nil || os.Rename(s.apkFile(a), filepath.Join(s.retiredDir(), a.SHA256+".apk")) != nil {
		os.Remove(s.apkFile(a))
	}
	now := time.Now()
	os.Chtimes(filepath.Join(s.retiredDir(), a.SHA256+".apk"), now, now)
	s.pruneRetiredAPKs()
}

func (s *Server) pruneRetiredAPKs() {
	entries, _ := os.ReadDir(s.retiredDir())
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > retiredFor {
			os.Remove(filepath.Join(s.retiredDir(), e.Name()))
		}
	}
}

// serveRetiredAPK serves a replaced build an out-of-date index still lists.
func (s *Server) serveRetiredAPK(w http.ResponseWriter, r *http.Request, sha string) bool {
	if !shaRE.MatchString(sha) {
		return false
	}
	f, err := os.Open(filepath.Join(s.retiredDir(), sha+".apk"))
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || time.Since(info.ModTime()) > retiredFor {
		return false
	}
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+sha+`.apk"`)
	http.ServeContent(w, r, "", info.ModTime(), f)
	return true
}

var shaRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Server) iconFile(a store.App) string { return filepath.Join(s.appsDir(), a.SHA256+".png") }

// updateServerURL is where devices find the update server: the HTTPS API on
// the host they reached EdgeTAK by.
func (s *Server) updateServerURL(host string) string {
	_, port, err := net.SplitHostPort(s.Addrs["https"])
	if err != nil || host == "" {
		return ""
	}
	return "https://" + net.JoinHostPort(host, port) + "/update"
}

// updateServerPrefs are the ATAK settings that turn the update server on,
// for device profiles; empty when there is nothing to offer.
func (s *Server) updateServerPrefs(host string) string {
	url := s.updateServerURL(host)
	if url == "" || s.Store.UpdateServer().DontConfigureDevices || len(s.Store.Apps()) == 0 {
		return ""
	}
	return `<entry key="appMgmtEnableUpdateServer" class="class java.lang.Boolean">true</entry>` +
		`<entry key="atakUpdateServerUrl" class="class java.lang.String">` + xmlEscape(url) + `</entry>`
}

func (s *Server) appRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /update/{path...}", s.authed(s.updateServer))

	mux.HandleFunc("GET /admin/api/apps", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.appsView(r))
	}))
	mux.HandleFunc("POST /admin/api/apps", s.admin(s.uploadAPKs))
	mux.HandleFunc("DELETE /admin/api/apps/{id}", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		a, err := s.Store.DeleteApp(r.PathValue("id"))
		if err != nil {
			jsonError(w, http.StatusNotFound, "not found")
			return
		}
		os.Remove(s.apkFile(a))
		os.Remove(s.iconFile(a))
		s.Log.Info("ATAK app removed", "admin", id.Username, "package", a.Package, "version", a.Version)
		writeJSON(w, http.StatusOK, s.appsView(r))
	}))
	mux.HandleFunc("GET /admin/api/apps/{id}/icon", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		a, ok := s.app(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		w.Write(s.appIcon(a))
	}))
	mux.HandleFunc("PUT /admin/api/apps/{id}/icon", s.admin(s.changeAppIcon))
	// Offer an APK to ATAK as an app or a plugin ("" = as the APK says).
	mux.HandleFunc("PUT /admin/api/apps/{id}/kind", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req struct {
			Kind string `json:"kind"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil || (req.Kind != "" && req.Kind != "app" && req.Kind != "plugin") {
			jsonError(w, http.StatusBadRequest, "choose app or plugin")
			return
		}
		a, ok := s.app(r.PathValue("id"))
		if !ok {
			jsonError(w, http.StatusNotFound, "no such APK")
			return
		}
		// Choosing what the APK already says clears the override.
		if (req.Kind == "plugin") == (a.PluginAPI != "") {
			req.Kind = ""
		}
		if err := s.Store.SetAppKind(a.SHA256, req.Kind); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.Log.Info("ATAK app type changed", "admin", id.Username, "package", a.Package, "kind", firstNonEmpty(req.Kind, "detected"))
		writeJSON(w, http.StatusOK, s.appsView(r))
	}))
	// Offer devices this build of its package (or, off, the newest again).
	mux.HandleFunc("PUT /admin/api/apps/{id}/offered", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req struct {
			Offered bool `json:"offered"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid request")
			return
		}
		a, ok := s.app(r.PathValue("id"))
		if !ok {
			jsonError(w, http.StatusNotFound, "no such APK")
			return
		}
		if err := s.Store.SetAppOffered(a.SHA256, req.Offered); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if req.Offered {
			s.Log.Info("ATAK app build chosen for devices", "admin", id.Username, "package", a.Package, "version", a.Version)
		} else {
			s.Log.Info("ATAK app back to its newest build", "admin", id.Username, "package", a.Package)
		}
		writeJSON(w, http.StatusOK, s.appsView(r))
	}))
	mux.HandleFunc("GET /admin/api/apps/{id}/apk", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		a, ok := s.app(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		s.serveAPK(w, r, a, firstNonEmpty(a.FileName, a.Package+".apk"))
	}))
	mux.HandleFunc("PUT /admin/api/apps/settings", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		// Either setting; one left out stays as it is.
		var req struct {
			ConfigureDevices *bool `json:"configure_devices"`
			VersionChoice    *bool `json:"version_choice"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
			jsonError(w, http.StatusBadRequest, "invalid request")
			return
		}
		v := s.Store.UpdateServer()
		if req.ConfigureDevices != nil {
			v.DontConfigureDevices = !*req.ConfigureDevices
		}
		if req.VersionChoice != nil {
			v.VersionChoice = *req.VersionChoice
		}
		if err := s.Store.SetUpdateServer(v); err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.Log.Info("update server settings changed", "admin", id.Username, "configure_devices", !v.DontConfigureDevices, "version_choice", v.VersionChoice)
		writeJSON(w, http.StatusOK, s.appsView(r))
	}))
}

func (s *Server) app(id string) (store.App, bool) {
	for _, a := range s.Store.Apps() {
		if a.SHA256 == id {
			return a, true
		}
	}
	return store.App{}, false
}

func (s *Server) appIcon(a store.App) []byte {
	if a.HasIcon {
		if b, err := os.ReadFile(s.iconFile(a)); err == nil {
			return b
		}
	}
	return apps.Placeholder()
}

type appView struct {
	store.App
	ATAKVersion string `json:"atak_version,omitempty"`
	IsPlugin    bool   `json:"is_plugin"` // what ATAK is told
}

func (s *Server) appsView(r *http.Request) map[string]any {
	list := []appView{}
	for _, a := range s.Store.Apps() {
		list = append(list, appView{App: a, ATAKVersion: apps.ATAKVersion(a.PluginAPI), IsPlugin: a.IsPlugin()})
	}
	host := s.Cfg.PublicHost
	if host == "" {
		host, _, _ = net.SplitHostPort(r.Host)
	}
	return map[string]any{"apps": list, "url": s.updateServerURL(host), "configure_devices": !s.Store.UpdateServer().DontConfigureDevices, "version_choice": s.Store.UpdateServer().VersionChoice, "versions": apps.Versions(s.Store.Apps())}
}

// updateServer answers ATAK: the index (general, or for one ATAK version)
// and the APKs it lists.
func (s *Server) updateServer(w http.ResponseWriter, r *http.Request, id *identity) {
	path := strings.Trim(r.PathValue("path"), "/")
	all := s.Store.Apps()
	version := ""
	if first, rest, ok := strings.Cut(path, "/"); ok && first != "apk" {
		// ATAK first asks for <url>/<its version>/product.infz: answer with
		// the builds that version loads.
		if !apps.IsVersion(first) {
			http.NotFound(w, r)
			return
		}
		version, path = first, rest
	}
	list := apps.Select(all, version)
	switch {
	case path == "repositories.inf" && version == "":
		// ATAK's Check Versions ("update server 2.0"), when turned on.
		vs := apps.Versions(all)
		if len(vs) == 0 || !s.Store.UpdateServer().VersionChoice {
			http.NotFound(w, r)
			return
		}
		data := strings.Join(vs, "\n") + "\n"
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		io.WriteString(w, data)
	case path == "product.infz":
		data, err := apps.ProductInfz(list, s.appIcon)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data)
	case path == "product.inf":
		data := apps.ProductInf(list)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
		w.Write(data)
	case strings.HasPrefix(path, "apk/") && strings.HasSuffix(path, ".apk"):
		sha := strings.TrimSuffix(strings.TrimPrefix(path, "apk/"), ".apk")
		a, ok := s.app(sha)
		if !ok {
			if s.serveRetiredAPK(w, r, sha) {
				s.Log.Info("replaced ATAK app build downloaded (the device should sync its plugin list)", "user", id.Username, "sha256", sha)
				return
			}
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet {
			s.Log.Info("ATAK app downloaded", "user", id.Username, "package", a.Package, "version", a.Version)
		}
		s.serveAPK(w, r, a, a.Package+"-"+firstNonEmpty(a.Version, "apk")+".apk")
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) serveAPK(w http.ResponseWriter, r *http.Request, a store.App, name string) {
	f, err := os.Open(s.apkFile(a))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("Content-Disposition", `attachment; filename="`+sanitize(name)+`"`)
	http.ServeContent(w, r, "", a.Uploaded, f)
}

// redrawAppIcons gives APKs stored without an icon one, if this version of
// EdgeTAK can now draw it (vector and adaptive icons, from v0.10.2).
func (s *Server) redrawAppIcons() {
	for _, a := range s.Store.Apps() {
		if a.HasIcon {
			continue
		}
		info, err := apps.ReadAPK(s.apkFile(a))
		if err != nil || len(info.Icon) == 0 {
			continue
		}
		if os.WriteFile(s.iconFile(a), info.Icon, 0o640) == nil && s.Store.SetAppIcon(a.SHA256, true) == nil {
			s.Log.Info("ATAK app icon drawn", "package", a.Package)
		}
	}
}

// changeAppIcon replaces an APK's icon with an uploaded image (PNG, JPEG or
// WebP), stored as PNG.
func (s *Server) changeAppIcon(w http.ResponseWriter, r *http.Request, id *identity) {
	a, ok := s.app(r.PathValue("id"))
	if !ok {
		jsonError(w, http.StatusNotFound, "not found")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxIcon))
	if err != nil {
		jsonError(w, http.StatusRequestEntityTooLarge, "icons can be up to 2 MB")
		return
	}
	png, err := apps.IconPNG(data)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.WriteFile(s.iconFile(a), png, 0o640); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.Store.SetAppIcon(a.SHA256, true); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Log.Info("ATAK app icon changed", "admin", id.Username, "package", a.Package)
	writeJSON(w, http.StatusOK, s.appsView(r))
}

// uploadAPKs adds the APKs in a multipart upload (field "apk", one or more).
func (s *Server) uploadAPKs(w http.ResponseWriter, r *http.Request, id *identity) {
	r.Body = http.MaxBytesReader(w, r.Body, 4*maxAPK)
	mr, err := r.MultipartReader()
	if err != nil {
		jsonError(w, http.StatusBadRequest, "send the APKs as multipart form data")
		return
	}
	if err := os.MkdirAll(s.appsDir(), 0o750); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var added []string
	var problems []string
	for {
		part, err := mr.NextPart()
		if err != nil {
			break
		}
		if part.FormName() != "apk" {
			part.Close()
			continue
		}
		name := filepath.Base(strings.ReplaceAll(part.FileName(), `\`, "/"))
		a, err := s.addAPK(part, name, id)
		part.Close()
		if err != nil {
			problems = append(problems, name+": "+err.Error())
			continue
		}
		added = append(added, a.Name+" "+a.Version)
	}
	if len(added) == 0 && len(problems) == 0 {
		jsonError(w, http.StatusBadRequest, "no APK in the upload")
		return
	}
	view := s.appsView(r)
	view["added"], view["problems"] = added, problems
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) addAPK(src io.Reader, name string, id *identity) (*store.App, error) {
	tmp, err := os.CreateTemp(s.appsDir(), ".upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(src, maxAPK+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("upload failed: %w", err)
	}
	if n > maxAPK {
		return nil, errors.New("APKs can be up to 512 MB")
	}
	info, err := apps.ReadAPK(tmp.Name())
	if err != nil {
		return nil, errors.New("not an Android app (APK) EdgeTAK can read")
	}
	a := store.App{SHA256: hex.EncodeToString(h.Sum(nil)), Package: info.Package, Name: info.Name, Version: info.Version,
		VersionCode: info.VersionCode, MinSDK: info.MinSDK, PluginAPI: info.PluginAPI, Description: info.Description,
		Size: n, HasIcon: len(info.Icon) > 0, FileName: name, Uploader: id.Username, Uploaded: time.Now().UTC()}
	if err := os.Rename(tmp.Name(), s.apkFile(a)); err != nil {
		return nil, err
	}
	if a.HasIcon {
		if err := os.WriteFile(s.iconFile(a), info.Icon, 0o640); err != nil {
			a.HasIcon = false
		}
	}
	// A build without a readable icon keeps the icon of the build it replaces
	// (one an admin may have set).
	if !a.HasIcon {
		for _, old := range s.Store.Apps() {
			if old.Package == a.Package && old.PluginAPI == a.PluginAPI && old.HasIcon && old.SHA256 != a.SHA256 {
				if b, err := os.ReadFile(s.iconFile(old)); err == nil && os.WriteFile(s.iconFile(a), b, 0o640) == nil {
					a.HasIcon = true
				}
			}
		}
	}
	replaced, err := s.Store.PutApp(a)
	if err != nil {
		return nil, err
	}
	for _, old := range replaced {
		s.retireAPK(old)
		os.Remove(s.iconFile(old))
	}
	s.Log.Info("ATAK app added", "admin", id.Username, "package", a.Package, "name", a.Name, "version", a.Version,
		"plugin_api", a.PluginAPI, "replaced", len(replaced))
	return &a, nil
}
