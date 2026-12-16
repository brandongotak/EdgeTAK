package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/logbuf"
)

// The Server log page: EdgeTAK's recent log lines, for admins without
// shell access.

var logRank = map[string]int{"DEBUG": 0, "INFO": 1, "WARN": 2, "ERROR": 3}

const maxLogLines = 2000

func (s *Server) logRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/logs", s.admin(s.serverLog))
	mux.HandleFunc("GET /admin/api/logs/download", s.admin(s.downloadServerLog))
}

// logEntries are the kept lines at level or above that contain q (any
// case), oldest first.
func (s *Server) logEntries(level, q string) []logbuf.Entry {
	if s.Logs == nil {
		return []logbuf.Entry{}
	}
	min := logRank[strings.ToUpper(level)]
	q = strings.ToLower(strings.TrimSpace(q))
	out := []logbuf.Entry{}
	for _, e := range s.Logs.Entries() {
		if logRank[e.Level] < min {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Msg+" "+e.Attrs), q) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func (s *Server) serverLog(w http.ResponseWriter, r *http.Request, _ *identity) {
	q := r.URL.Query()
	es := s.logEntries(q.Get("level"), q.Get("q"))
	total := len(es)
	if len(es) > maxLogLines {
		es = es[len(es)-maxLogLines:]
	}
	counts := map[string]int{}
	since := time.Now().Add(-24 * time.Hour)
	for _, e := range s.logEntries("WARN", "") {
		if e.Time.After(since) {
			counts[strings.ToLower(e.Level)]++
		}
	}
	v := map[string]any{"entries": es, "matching": total, "counts_24h": counts, "kept": 0, "level": s.Cfg.LogLevel}
	if s.Logs != nil {
		v["kept"], v["started"] = s.Logs.Capacity(), s.Logs.Started()
	}
	writeJSON(w, http.StatusOK, v)
}

// downloadServerLog sends the kept lines as text, as the log file has them.
func (s *Server) downloadServerLog(w http.ResponseWriter, r *http.Request, _ *identity) {
	q := r.URL.Query()
	var b strings.Builder
	for _, e := range s.logEntries(q.Get("level"), q.Get("q")) {
		fmt.Fprintf(&b, "time=%s level=%s msg=%s", e.Time.Format(time.RFC3339Nano), e.Level, strconv.Quote(e.Msg))
		if e.Attrs != "" {
			b.WriteString(" " + e.Attrs)
		}
		b.WriteByte('\n')
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="edgetak-log-%s.txt"`, time.Now().Format("20060102-150405")))
	w.Write([]byte(b.String()))
}
