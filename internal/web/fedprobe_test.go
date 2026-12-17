package web

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
)

// TestFederationProbe: the connect wizard's check reports which ports
// answer, and why the others don't.
func TestFederationProbe(t *testing.T) {
	s := guardServer(t)
	s.FederationDial = func(addr string) (net.Conn, error) {
		if strings.HasSuffix(addr, ":9001") {
			a, b := net.Pipe()
			b.Close() // answers, then hangs up: no CA to fetch
			return a, nil
		}
		return nil, errors.New("dial tcp " + addr + ": connectex: No connection could be made because the target machine actively refused it.")
	}
	for _, bad := range []string{`{"address":""}`, `{"address":"https://tak.example.com"}`, `{"address":"a b"}`} {
		if w := call(t, s.probeFederate, "POST", "/", bad, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	w := call(t, s.probeFederate, "POST", "/", `{"address":"tak.example.com","ports":[443,9001,70000]}`, nil)
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}
	var res probeResult
	json.Unmarshal(w.Body.Bytes(), &res)
	open := map[int]bool{}
	for _, p := range res.Ports {
		open[p.Port] = p.Open
		if !p.Open && !strings.Contains(p.Error, "refused") {
			t.Errorf("port %d error %q", p.Port, p.Error)
		}
	}
	if len(res.Ports) != 4 || !open[9001] || open[9002] || open[8446] || open[443] {
		t.Errorf("ports %+v", res.Ports)
	}
	if res.CA != nil || res.CAError == "" {
		t.Errorf("CA %+v, error %q", res.CA, res.CAError)
	}
}
