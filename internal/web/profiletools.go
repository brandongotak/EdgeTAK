package web

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

// Device profile tools: the device list for aiming a profile at devices,
// a preview of what one user's device gets, and export/import of profiles
// as a zip of profile.json and its files.

func (s *Server) profileToolRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/profiles/devices", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.knownDevices())
	}))
	mux.HandleFunc("GET /admin/api/profiles/preview", s.admin(s.previewProfile))
	mux.HandleFunc("GET /admin/api/profiles/{id}/export", s.admin(s.exportProfile))
	mux.HandleFunc("POST /admin/api/profiles/import", s.admin(s.importProfile))
}

// knownDevice is a device that has enrolled or is connected.
type knownDevice struct {
	UID       string `json:"uid"`
	User      string `json:"user"`
	Callsign  string `json:"callsign,omitempty"`
	Connected bool   `json:"connected"`
}

// knownDevices lists the devices of current users: those given a
// certificate by enrollment (with their clientUid), and those connected.
func (s *Server) knownDevices() []knownDevice {
	users := map[string]bool{}
	for _, u := range s.Store.Users() {
		users[u.Username] = true
	}
	byUID := map[string]*knownDevice{}
	for _, c := range s.Store.Certs() {
		if c.Revoked || !users[c.CommonName] || !deviceUIDRE.MatchString(c.ClientUID) || c.ClientUID == "admin-issued" || c.ClientUID == "simulator" {
			continue
		}
		if byUID[c.ClientUID] == nil {
			byUID[c.ClientUID] = &knownDevice{UID: c.ClientUID, User: c.CommonName}
		}
	}
	for _, c := range s.Router.Clients() {
		uid, callsign := c.Identity()
		if uid == "" || c.Username == "" || !users[c.Username] {
			continue
		}
		d := byUID[uid]
		if d == nil {
			d = &knownDevice{UID: uid, User: c.Username}
			byUID[uid] = d
		}
		d.User, d.Callsign, d.Connected = c.Username, callsign, true
	}
	out := make([]knownDevice, 0, len(byUID))
	for _, d := range byUID {
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b knownDevice) int {
		if c := strings.Compare(strings.ToLower(a.User), strings.ToLower(b.User)); c != 0 {
			return c
		}
		return strings.Compare(a.UID, b.UID)
	})
	return out
}

type previewSetting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type previewFile struct {
	Name     string           `json:"name"`
	From     string           `json:"from"`
	Size     int64            `json:"size"`
	Settings []previewSetting `json:"settings,omitempty"`
}

var prefEntryRE = regexp.MustCompile(`<entry\s+key="([^"]*)"[^>]*>([^<]*)</entry>`)

// prefSettings lists the settings in a .pref file.
func prefSettings(data []byte) []previewSetting {
	var out []previewSetting
	for _, m := range prefEntryRE.FindAllSubmatch(data, 500) {
		out = append(out, previewSetting{Key: html.UnescapeString(string(m[1])), Value: html.UnescapeString(string(m[2]))})
	}
	return out
}

// previewProfile shows what ?user's device (?device, a UID, optional)
// gets when it enrolls (?kind=enrollment) or connects for the first time
// (connection), or downloads that package (?download=1).
func (s *Server) previewProfile(w http.ResponseWriter, r *http.Request, _ *identity) {
	q := r.URL.Query()
	u, ok := s.Store.User(q.Get("user"))
	if !ok {
		jsonError(w, http.StatusBadRequest, "choose a user")
		return
	}
	kind := "Connection"
	if q.Get("kind") == "enrollment" {
		kind = "Enrollment"
	}
	host := s.deviceHost(r)
	if host == "" {
		host = s.Cfg.ServerName
	}
	entries, sent := s.deviceProfileEntries(kind, host, s.fromUser(u), q.Get("device"), time.Time{})
	if q.Get("download") == "1" {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="`+sanitize(u.Username)+`-`+strings.ToLower(kind)+`-profile.zip"`)
		if err := writeProfilePackage(w, "ProfileMissionPackage-preview", kind, entries); err != nil {
			s.Log.Warn("profile preview", "err", err)
		}
		return
	}
	files := []previewFile{}
	for _, e := range entries {
		f := previewFile{Name: e.name, From: e.from, Size: int64(len(e.data))}
		data := e.data
		if e.path != "" {
			if st, err := os.Stat(e.path); err == nil {
				f.Size = st.Size()
			}
			if strings.HasSuffix(strings.ToLower(e.name), ".pref") && f.Size <= 1<<20 {
				data, _ = os.ReadFile(e.path)
			}
		}
		if strings.HasSuffix(strings.ToLower(e.name), ".pref") {
			f.Settings = prefSettings(data)
		}
		files = append(files, f)
	}
	if sent == nil {
		sent = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"host": host, "profiles": sent, "files": files})
}

// profileExport is profile.json in an exported profile.
type profileExport struct {
	Format       string              `json:"format"` // "edgetak-device-profile"
	Version      int                 `json:"version"`
	Name         string              `json:"name"`
	Groups       []string            `json:"groups"`
	Users        []string            `json:"users,omitempty"`
	Devices      []string            `json:"devices,omitempty"`
	Active       bool                `json:"active"`
	OnEnrollment bool                `json:"on_enrollment"`
	OnConnect    bool                `json:"on_connect"`
	Prefs        []store.ProfilePref `json:"prefs"`
	Files        []store.ProfileFile `json:"files"`
}

const profileFormat = "edgetak-device-profile"

func (s *Server) exportProfile(w http.ResponseWriter, r *http.Request, id *identity) {
	p, ok := s.Store.DeviceProfile(r.PathValue("id"))
	if !ok {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}
	meta, _ := json.MarshalIndent(profileExport{Format: profileFormat, Version: 1, Name: p.Name, Groups: p.Groups, Users: p.Users, Devices: p.Devices,
		Active: p.Active, OnEnrollment: p.OnEnrollment, OnConnect: p.OnConnect, Prefs: p.Prefs, Files: p.Files}, "", "  ")
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+sanitize(p.Name)+`.edgetak-profile.zip"`)
	zw := zip.NewWriter(w)
	fw, _ := zw.CreateHeader(&zip.FileHeader{Name: "profile.json", Method: zip.Deflate, Modified: time.Now()})
	fw.Write(meta)
	for _, f := range p.Files {
		path, err := s.profileFilePath(p.ID, f.Name)
		if err != nil {
			continue
		}
		src, err := os.Open(path)
		if err != nil {
			s.Log.Warn("profile export", "profile", p.Name, "file", f.Name, "err", err)
			continue
		}
		fw, err := zw.CreateHeader(&zip.FileHeader{Name: "files/" + f.Name, Method: zip.Deflate, Modified: f.Added})
		if err == nil {
			_, err = io.Copy(fw, src)
		}
		src.Close()
		if err != nil {
			s.Log.Warn("profile export", "profile", p.Name, "err", err)
			return
		}
	}
	zw.Close()
	s.Log.Info("device profile exported", "admin", id.Username, "profile", p.Name)
}

const maxProfileImport = 2 << 30

// importProfile makes a new profile from an exported one (multipart: file).
// It starts turned off, so nothing reaches devices before an admin looks;
// groups and users this server doesn't have are left out.
func (s *Server) importProfile(w http.ResponseWriter, r *http.Request, id *identity) {
	r.Body = http.MaxBytesReader(w, r.Body, maxProfileImport+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		jsonError(w, http.StatusBadRequest, "send the file as multipart form data")
		return
	}
	var part io.ReadCloser
	for {
		pt, err := mr.NextPart()
		if err != nil {
			break
		}
		if pt.FormName() == "file" {
			part = pt
			break
		}
		pt.Close()
	}
	if part == nil {
		jsonError(w, http.StatusBadRequest, "no file")
		return
	}
	defer part.Close()
	if err := os.MkdirAll(s.profilesDir(), 0o750); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp, err := os.CreateTemp(s.profilesDir(), ".import-*")
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, err := io.Copy(tmp, io.LimitReader(part, maxProfileImport+1))
	if err != nil || n > maxProfileImport {
		jsonError(w, http.StatusBadRequest, "upload failed or larger than 2 GB")
		return
	}
	p, dropped, err := s.readProfileZip(tmp, n, id.Username)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.Log.Info("device profile imported", "admin", id.Username, "profile", p.Name, "files", len(p.Files), "settings", len(p.Prefs), "left_out", dropped)
	writeJSON(w, http.StatusOK, map[string]any{"profile": p, "left_out": dropped})
}

var errNotProfile = errors.New("this isn't an exported EdgeTAK device profile (a zip with profile.json)")

func (s *Server) readProfileZip(f *os.File, size int64, admin string) (store.DeviceProfile, []string, error) {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return store.DeviceProfile{}, nil, errNotProfile
	}
	files := map[string]*zip.File{}
	for _, zf := range zr.File {
		files[zf.Name] = zf
	}
	var meta profileExport
	if zf := files["profile.json"]; zf == nil {
		return store.DeviceProfile{}, nil, errNotProfile
	} else if rc, err := zf.Open(); err != nil {
		return store.DeviceProfile{}, nil, errNotProfile
	} else {
		err = json.NewDecoder(io.LimitReader(rc, 1<<20)).Decode(&meta)
		rc.Close()
		if err != nil || meta.Format != profileFormat {
			return store.DeviceProfile{}, nil, errNotProfile
		}
	}
	if meta.Version > 1 {
		return store.DeviceProfile{}, nil, errors.New("this profile was exported by a newer EdgeTAK: update this server first")
	}
	name := truncate(strings.TrimSpace(meta.Name), 100)
	if name == "" {
		name = "Imported profile"
	}
	if slices.ContainsFunc(s.Store.DeviceProfiles(), func(p store.DeviceProfile) bool { return strings.EqualFold(p.Name, name) }) {
		name = truncate(name, 88) + " (imported)"
	}
	prefs, err := validPrefs(meta.Prefs)
	if err != nil {
		return store.DeviceProfile{}, nil, err
	}
	var dropped []string
	var groups []string
	for _, g := range cleanGroups(meta.Groups) {
		if _, ok := s.Store.Group(g); ok {
			groups = append(groups, g)
		} else {
			dropped = append(dropped, "group "+g)
		}
	}
	var users []string
	for _, u := range meta.Users {
		if _, ok := s.Store.User(u); ok && !slices.Contains(users, u) {
			users = append(users, u)
		} else if !ok {
			dropped = append(dropped, "user "+u)
		}
	}
	_, devices, err := s.profileAudience(nil, meta.Devices)
	if err != nil {
		return store.DeviceProfile{}, nil, err
	}
	// Aimed at someone who isn't here: don't let it become everyone's.
	if len(groups) == 0 && len(users) == 0 && len(devices) == 0 && len(dropped) > 0 {
		return store.DeviceProfile{}, nil, fmt.Errorf("none of its groups or users are on this server (%s): make them first", strings.Join(dropped, ", "))
	}
	now := time.Now().UTC()
	p := store.DeviceProfile{ID: uuid(), Name: name, Groups: groups, Users: users, Devices: devices, Active: false,
		OnEnrollment: meta.OnEnrollment, OnConnect: meta.OnConnect, Prefs: prefs, Files: []store.ProfileFile{},
		Created: now, CreatedBy: admin, Updated: now}
	if p.Groups == nil {
		p.Groups = []string{}
	}
	cleanup := func() {
		if path, err := s.profileFilePath(p.ID, "x"); err == nil {
			os.RemoveAll(filepath.Dir(path))
		}
	}
	for _, mf := range meta.Files {
		zf := files["files/"+mf.Name]
		final, err := s.profileFilePath(p.ID, mf.Name)
		if zf == nil || err != nil || slices.ContainsFunc(p.Files, func(f store.ProfileFile) bool { return f.Name == mf.Name }) {
			cleanup()
			return store.DeviceProfile{}, nil, fmt.Errorf("the file %q is missing from the zip or has an invalid name", mf.Name)
		}
		pf, err := copyProfileFile(zf, final)
		if err == nil && mf.SHA256 != "" && !strings.EqualFold(mf.SHA256, pf.SHA256) {
			err = fmt.Errorf("%s doesn't match its checksum: the zip is damaged", mf.Name)
		}
		if err != nil {
			cleanup()
			return store.DeviceProfile{}, nil, err
		}
		p.Files = append(p.Files, pf)
	}
	if err := s.Store.PutDeviceProfile(p); err != nil {
		cleanup()
		return store.DeviceProfile{}, nil, err
	}
	return p, dropped, nil
}

func copyProfileFile(zf *zip.File, final string) (store.ProfileFile, error) {
	name := filepath.Base(final)
	if zf.UncompressedSize64 > maxProfileFile {
		return store.ProfileFile{}, fmt.Errorf("%s is larger than 512 MB", name)
	}
	if err := os.MkdirAll(filepath.Dir(final), 0o750); err != nil {
		return store.ProfileFile{}, err
	}
	rc, err := zf.Open()
	if err != nil {
		return store.ProfileFile{}, fmt.Errorf("%s: %w", name, err)
	}
	defer rc.Close()
	out, err := os.Create(final)
	if err != nil {
		return store.ProfileFile{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(rc, maxProfileFile+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxProfileFile {
		err = fmt.Errorf("%s is larger than 512 MB", name)
	}
	if err != nil {
		return store.ProfileFile{}, fmt.Errorf("%s: %w", name, err)
	}
	return store.ProfileFile{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), Added: time.Now().UTC()}, nil
}
