package logbuf

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func TestBuffer(t *testing.T) {
	var out bytes.Buffer
	b := New(3)
	log := slog.New(b.Handler(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelInfo})))
	log.Debug("hidden")
	log.With("component", "mumble").WithGroup("g").Warn("restarted", "n", 2)
	for i := range 3 {
		log.Info(fmt.Sprintf("line %d", i), "msg2", "a b")
	}
	es := b.Entries()
	if len(es) != 3 || es[0].Msg != "line 0" || es[2].Msg != "line 2" || es[2].Seq != 4 {
		t.Fatalf("entries: %+v", es)
	}
	if es[0].Attrs != `msg2="a b"` || es[0].Level != "INFO" {
		t.Errorf("attrs: %q %q", es[0].Attrs, es[0].Level)
	}
	if strings.Contains(out.String(), "hidden") || strings.Count(out.String(), "\n") != 4 {
		t.Errorf("inner got: %s", out.String())
	}

	b2 := New(10)
	log2 := slog.New(b2.Handler(slog.NewTextHandler(&out, nil)))
	log2.With("component", "mumble").WithGroup("g").Warn("restarted", "n", 2)
	if e := b2.Entries(); len(e) != 1 || e[0].Attrs != "component=mumble g.n=2" || e[0].Level != "WARN" {
		t.Errorf("with attrs: %+v", e)
	}
}
