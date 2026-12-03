package mission

import (
	"archive/zip"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Archive writes a mission's files and map items to w as a data package
// that ATAK can import, and returns its file name. The mission is read
// under the lock and the files are then streamed: an archive can be large.
func (s *Service) Archive(name string, c Caller, w io.Writer) (string, error) {
	type file struct{ entry, path string }
	type item struct{ entry, xml string }
	var files []file
	var items []item
	s.mu.RLock()
	m, _, err := s.require(name, c, PermRead)
	if err != nil {
		s.mu.RUnlock()
		return "", err
	}
	guid, mname := m.GUID, m.Name
	for _, ci := range m.Contents {
		p, ok := s.store.Package(ci.Hash)
		if !ok {
			continue
		}
		// The name comes from the uploader: keep it to one plain path part,
		// whatever separator the device unpacking it uses.
		files = append(files, file{p.Hash + "/" + entryName(p.Name), filepath.Join(s.PackageDir, p.Hash)})
	}
	for _, u := range m.UIDs {
		if x, ok := m.CoT[u.UID]; ok {
			items = append(items, item{safeName(u.UID) + "/" + safeName(u.UID) + ".cot", stripMarti(x)})
		}
	}
	s.mu.RUnlock()

	zw := zip.NewWriter(w)
	add := func(name string, r io.Reader) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Now()})
		if err != nil {
			return err
		}
		_, err = io.Copy(w, r)
		return err
	}
	var entries []string
	for _, f := range files {
		fh, err := os.Open(f.path)
		if err != nil {
			continue
		}
		err = add(f.entry, fh)
		fh.Close()
		if err != nil {
			return "", err
		}
		entries = append(entries, f.entry)
	}
	for _, it := range items {
		if err := add(it.entry, strings.NewReader(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`+it.xml)); err != nil {
			return "", err
		}
		entries = append(entries, it.entry)
	}
	var man strings.Builder
	man.WriteString(`<MissionPackageManifest version="2"><Configuration>`)
	man.WriteString(`<Parameter name="uid" value="` + guid + `"/>`)
	man.WriteString(`<Parameter name="name" value="` + xmlEsc(mname) + `"/>`)
	man.WriteString(`<Parameter name="mission_name" value="` + xmlEsc(mname) + `"/>`)
	man.WriteString(`<Parameter name="mission_guid" value="` + guid + `"/>`)
	man.WriteString(`</Configuration><Contents>`)
	for _, e := range entries {
		man.WriteString(`<Content ignore="false" zipEntry="` + xmlEsc(e) + `"/>`)
	}
	man.WriteString(`</Contents></MissionPackageManifest>`)
	if err := add("MANIFEST/manifest.xml", strings.NewReader(man.String())); err != nil {
		return "", err
	}
	return safeName(mname) + ".zip", zw.Close()
}

// ArchiveName checks that c may read the mission and returns the file name
// Archive gives its package.
func (s *Service) ArchiveName(name string, c Caller) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, _, err := s.require(name, c, PermRead)
	if err != nil {
		return "", err
	}
	return safeName(m.Name) + ".zip", nil
}

// entryName makes an uploaded file name safe as one zip path part.
func entryName(name string) string {
	name = filepath.Base(strings.NewReplacer("\\", "/", ":", "_").Replace(name))
	name = path.Base(name)
	if name == "." || name == ".." || name == "/" || name == "" {
		return "file"
	}
	return name
}

func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' {
			return r
		}
		return '_'
	}, s)
}
