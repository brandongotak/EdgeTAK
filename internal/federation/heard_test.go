package federation

import (
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

func TestHeardUsers(t *testing.T) {
	s := newSession(&Manager{}, store.Federate{ID: "f1"})
	s.noteHeard("U1", "Alpha")
	s.noteHeard("U2", "Bravo")
	s.noteHeard("U1", "Alpha 2")
	s.heard["OLD"] = HeardUser{"OLD", "Old", time.Now().Add(-25 * time.Hour)}
	got := map[string]string{}
	for _, h := range s.heardUsers() {
		got[h.UID] = h.Callsign
	}
	if len(got) != 2 || got["U1"] != "Alpha 2" || got["U2"] != "Bravo" {
		t.Errorf("heard: %v", got)
	}
}
