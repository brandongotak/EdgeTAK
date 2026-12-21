package web

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/store"
)

// TestVideoRefusalLog: refused streams reach the Server log once, with why;
// a client that logs in after being asked leaves no trace.
func TestVideoRefusalLog(t *testing.T) {
	videoRefusalDelay = 100 * time.Millisecond
	t.Cleanup(func() { videoRefusalDelay = refusalWait })
	s := guardServer(t)
	w := &syncBuf{}
	s.Log = slog.New(slog.NewTextHandler(w, nil))
	logged := w.String
	s.Store.SetVideoSettings(store.VideoSettings{AnonPublish: "feeds"})

	icu := mediamtxAuth{IP: "203.0.113.5", Action: "publish", Path: "icu1", Protocol: "rtsp"}
	ok, why := s.authorizeMedia(icu)
	if ok || !strings.Contains(why, `no saved feed has the stream name "icu1"`) {
		t.Fatalf("anon publish to an unsaved name: %v %q", ok, why)
	}
	s.noteVideoRefusal(icu, why)
	s.noteVideoRefusal(icu, why) // TAK ICU retrying
	time.Sleep(300 * time.Millisecond)
	if n := strings.Count(logged(), "video stream refused"); n != 1 || !strings.Contains(logged(), "icu1") {
		t.Fatalf("log after a refusal without a login:\n%s", logged())
	}
	s.noteVideoRefusal(icu, why) // within the minute: not again
	time.Sleep(300 * time.Millisecond)
	if n := strings.Count(logged(), "video stream refused"); n != 1 {
		t.Fatalf("repeated within a minute: %d", n)
	}

	// A client asked for its login that then connects: nothing logged.
	obs := mediamtxAuth{IP: "198.51.100.7", Action: "publish", Path: "obs", Protocol: "rtmp"}
	s.noteVideoRefusal(obs, "no login sent")
	s.noteVideoAllowed(obs)
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(logged(), "obs") {
		t.Fatalf("challenge before login was logged:\n%s", logged())
	}

	// A wrong password is logged at once.
	s.noteVideoRefusal(mediamtxAuth{IP: "198.51.100.8", User: "alice", Action: "publish", Path: "cam"}, "invalid username or password")
	if !strings.Contains(logged(), "invalid username or password") {
		t.Fatalf("wrong password not logged:\n%s", logged())
	}
}

// syncBuf is a log destination safe to read while timers write to it.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *syncBuf) Write(p []byte) (int, error) { w.mu.Lock(); defer w.mu.Unlock(); return w.b.Write(p) }
func (w *syncBuf) String() string              { w.mu.Lock(); defer w.mu.Unlock(); return w.b.String() }
