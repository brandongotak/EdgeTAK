package web

import (
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/eventlog"
)

// CoT history replay: the recorded events over a time range, oldest first,
// for the console to play back on its map. Devices move along their position
// reports; markers, shapes and routes appear, change and are deleted; chat
// and alerts go to a feed beside the map.
//
// Map items made before the start are included as they were at the start
// (looking back up to replayLookback), so a replay doesn't begin on an empty
// map.

const (
	replayMaxEvents = 50_000
	replayLookback  = 7 * 24 * time.Hour // how far back to look for items already on the map
	replayDeviceAge = time.Hour          // devices' last positions before the start, shown if this recent
	replayMaxRange  = 31 * 24 * time.Hour
)

var (
	reStaleAttr = regexp.MustCompile(`<event\b[^>]*\bstale="([^"]+)"`)
	reDelLink   = regexp.MustCompile(`<link\b[^>]*\buid="([^"]+)"`)
)

// replayEvent is one event as the replay uses it.
type replayEvent struct {
	T        int64    `json:"t"`
	UID      string   `json:"uid"`
	Type     string   `json:"type"`
	Callsign string   `json:"callsign,omitempty"`
	From     string   `json:"from,omitempty"` // the sending device's callsign
	Lat      *float64 `json:"lat,omitempty"`
	Lon      *float64 `json:"lon,omitempty"`
	Remarks  string   `json:"remarks,omitempty"`
	SA       bool     `json:"sa,omitempty"`      // a device's own position report
	Stale    int64    `json:"stale,omitempty"`   // Unix ms when a map item goes stale
	Deletes  string   `json:"deletes,omitempty"` // the UID a delete removes
	XML      string   `json:"xml,omitempty"`     // map items only, to draw them
}

func toReplayEvent(e eventlog.Entry) replayEvent {
	v := replayEvent{T: e.T, UID: e.UID, Type: e.Type, Callsign: e.Callsign, From: e.FromCallsign, Remarks: e.Remarks, SA: e.SA}
	if e.HasPos {
		lat, lon := e.Lat, e.Lon
		v.Lat, v.Lon = &lat, &lon
	}
	switch {
	case e.Type == "t-x-d-d":
		if m := reDelLink.FindStringSubmatch(e.XML); m != nil {
			v.Deletes = m[1]
		}
	case e.SA, strings.HasPrefix(e.Type, "b-t-f"), strings.HasPrefix(e.Type, "t-"):
		// chat and control events are listed, not drawn
	default:
		v.XML = e.XML
		if m := reStaleAttr.FindStringSubmatch(e.XML); m != nil {
			if t, err := time.Parse(time.RFC3339Nano, m[1]); err == nil {
				v.Stale = t.UnixMilli()
			}
		}
	}
	return v
}

// cotReplay answers GET /admin/api/cot-history/replay with the same filters
// as the search (since, until, types, q, bbox). Devices' position reports are
// always included. Deletes are kept when they remove an item in the replay,
// whatever the filters.
func (s *Server) cotReplay(w http.ResponseWriter, r *http.Request, _ *identity) {
	q, err := cotQuery(r)
	if err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	now := time.Now()
	if q.Until.IsZero() || q.Until.After(now) {
		q.Until = now
	}
	if q.Since.IsZero() || q.Until.Sub(q.Since) > replayMaxRange {
		if !q.Since.IsZero() {
			jsonError(w, http.StatusBadRequest, "replay at most 31 days at a time")
			return
		}
		q.Since = q.Until.Add(-replayMaxRange)
	}
	if !q.Since.Before(q.Until) {
		jsonError(w, http.StatusBadRequest, "the start must be before the end")
		return
	}
	q.Positions = true
	since, until := q.Since.UnixMilli(), q.Until.UnixMilli()

	out := struct {
		Since     int64         `json:"since"`
		Until     int64         `json:"until"`
		Prior     []replayEvent `json:"prior"`  // items on the map at the start
		Events    []replayEvent `json:"events"` // oldest first
		Truncated bool          `json:"truncated"`
	}{Since: since, Until: until, Prior: []replayEvent{}, Events: []replayEvent{}}

	if s.CoTLog != nil {
		prior := map[string]eventlog.Entry{}
		var order []string
		known := map[string]bool{} // UIDs in the replay, whose deletes matter
		scan := q
		scan.Since, scan.Types, scan.Text, scan.BBox = q.Since.Add(-replayLookback), nil, "", nil
		err := s.CoTLog.Each(scan, func(e eventlog.Entry) bool {
			del := e.Type == "t-x-d-d"
			if e.T < since {
				switch {
				case del:
					if m := reDelLink.FindStringSubmatch(e.XML); m != nil {
						delete(prior, m[1])
					}
				case strings.HasPrefix(e.Type, "b-t-f"), strings.HasPrefix(e.Type, "t-"), !q.Match(withTime(e, since)):
				default:
					if _, ok := prior[e.UID]; !ok {
						order = append(order, e.UID)
					}
					prior[e.UID] = e
				}
				return true
			}
			v := toReplayEvent(e)
			if del {
				if _, before := prior[v.Deletes]; !known[v.Deletes] && !before {
					return true
				}
			} else if !q.Match(&e) {
				return true
			}
			if len(out.Events) >= replayMaxEvents {
				out.Truncated = true
				return false
			}
			known[e.UID] = true
			out.Events = append(out.Events, v)
			return true
		})
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, uid := range order {
			e, ok := prior[uid]
			if !ok || e.SA && since-e.T > replayDeviceAge.Milliseconds() {
				continue
			}
			v := toReplayEvent(e)
			if v.Stale != 0 && v.Stale < since {
				continue
			}
			out.Prior = append(out.Prior, v)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// withTime is e at another time, for applying the search's time range to an
// item made before the replay starts.
func withTime(e eventlog.Entry, t int64) *eventlog.Entry {
	e.T = t
	return &e
}
