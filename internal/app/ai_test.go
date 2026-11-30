package app

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/ai"
	"github.com/brandongotak/EdgeTAK/internal/cot"
)

// fakeModel answers like a model would: it calls the tool named in the
// question (when there is one), then answers with the tool's output.
type fakeModel struct {
	mu   sync.Mutex
	reqs []ai.Request
}

func (f *fakeModel) Complete(ctx context.Context, req ai.Request) (ai.Result, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	for _, t := range req.Tools {
		if strings.Contains(req.Prompt, t.Name) {
			out, err := t.Run(ctx, json.RawMessage(`{}`))
			if err != nil {
				out = "error " + err.Error()
			}
			return ai.Result{Text: "Here you go: " + out, Model: "fake", ToolCalls: 1}, nil
		}
	}
	if strings.Contains(req.System, "situation summaries") {
		return ai.Result{Text: "SUMMARY: quiet shift.", Model: "fake", InputTokens: 100, OutputTokens: 10}, nil
	}
	return ai.Result{Text: "Hello from the bot.", Model: "fake"}, nil
}

func (f *fakeModel) last() ai.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

// toBot is a GeoChat message to the bot, as ATAK sends a direct message.
func toBot(fromUID, fromCS, botUID, botCS, text string) *cot.Event {
	e := cot.NewEvent("b-t-f", "GeoChat."+fromUID+"."+botUID+"."+text[:1], "h-g-i-g-o", time.Hour)
	e.Detail.XML = `<__chat parent="RootContactGroup" groupOwner="false" messageId="m-` + fromUID + text + `" chatroom="` + botCS + `" id="` + botUID +
		`" senderCallsign="` + fromCS + `"><chatgrp uid0="` + fromUID + `" uid1="` + botUID + `" id="` + botUID + `"/></__chat>` +
		`<remarks source="BAO.F.ATAK.` + fromUID + `" to="` + botUID + `">` + text + `</remarks><marti><dest callsign="` + botCS + `"/></marti>`
	return e
}

// TestAI covers the AI settings, the chat bot (contact for its groups only,
// answers with lookups limited to the asker's groups, the hourly limit)
// and situation summaries (on demand and scheduled to webhooks).
func TestAI(t *testing.T) {
	a := startApp(t)
	for _, u := range [][2]string{{"cyan1", "Cyan"}, {"cyan2", "Cyan"}, {"red1", "Red"}} {
		if _, err := a.Store.CreateUser(u[0], "password-"+u[0], []string{u[1]}, false); err != nil {
			t.Fatal(err)
		}
	}
	call, _ := adminJSON(t, a)
	model := &fakeModel{}

	// Settings: a key is required for Anthropic and never shown back.
	if code, _ := call("PUT", "/admin/api/ai", map[string]any{"provider": "anthropic"}); code != 400 {
		t.Errorf("no key = %d", code)
	}
	if code, _ := call("PUT", "/admin/api/ai", map[string]any{"provider": "openai", "base_url": "http://x:11434/v1"}); code != 400 {
		t.Errorf("openai without a model = %d", code)
	}
	// A local model needs llama.cpp and a model file first; the page sees
	// what's missing, and a bad upload is refused.
	if code, res := call("PUT", "/admin/api/ai", map[string]any{"provider": "local", "local": map[string]any{"model": "x.gguf"}}); code != 400 {
		t.Errorf("local without llama.cpp = %d %v", code, res)
	}
	if code, res := call("PUT", "/admin/api/ai", map[string]any{"provider": "local", "local": map[string]any{"model": "x.gguf", "context": 1234}}); code != 400 {
		t.Errorf("odd context = %d %v", code, res)
	}
	if code, res := call("GET", "/admin/api/ai/local", nil); code != 200 || res["status"] == nil || res["default_threads"] == nil {
		t.Errorf("local status = %d %v", code, res)
	}
	if code, res := call("PUT", "/admin/api/ai/local/models/notes.gguf", "not a model"); code != 400 || !strings.Contains(fmt.Sprint(res["error"]), "GGUF") {
		t.Errorf("non-GGUF upload = %d %v", code, res)
	}
	if code, _ := call("PUT", "/admin/api/ai/local/models/..%2Fescape.gguf", "GGUF"); code != 400 && code != 404 {
		t.Errorf("path in a model name = %d", code)
	}
	code, v := call("PUT", "/admin/api/ai", map[string]any{"provider": "anthropic", "api_key": "sk-secret"})
	if code != 200 || v["has_key"] != true || v["model"] != "claude-opus-5-5" {
		t.Fatalf("settings = %d %v", code, v)
	}
	if raw, _ := json.Marshal(v); strings.Contains(string(raw), "sk-secret") {
		t.Error("the key is in the view")
	}
	// Keeping the key: saving without one.
	call("PUT", "/admin/api/ai", map[string]any{"provider": "anthropic", "model": "claude-opus-5-5"})
	if a.Store.AI().APIKey != "sk-secret" {
		t.Error("the key was lost")
	}
	a.Web.SetAIClient(func() (ai.Client, error) { return model, nil })

	// The bot, for Cyan.
	if code, _ := call("PUT", "/admin/api/ai/bot", map[string]any{"enabled": true}); code != 400 {
		t.Errorf("bot without a position = %d", code)
	}
	code, v = call("PUT", "/admin/api/ai/bot", map[string]any{"enabled": true, "callsign": "HELPER", "lat": 38.9, "lon": -77.0, "groups": []string{"Cyan"}, "per_hour": 3})
	if code != 200 {
		t.Fatalf("bot = %d %v", code, v)
	}
	botUID := v["bot_uid"].(string)

	c1cert, c2cert, rcert := enroll(t, a, "cyan1", "password-cyan1"), enroll(t, a, "cyan2", "password-cyan2"), enroll(t, a, "red1", "password-red1")
	c1 := mustDial(t, a, &c1cert)
	c1.expect(func(e *cot.Event) bool {
		return e.UID == botUID && e.Detail.Contact != nil && e.Detail.Contact.Callsign == "HELPER"
	}, "the bot's contact")
	red := mustDial(t, a, &rcert)
	red.expectNone(func(e *cot.Event) bool { return e.UID == botUID }, "the bot's contact on Red")
	c2 := mustDial(t, a, &c2cert)
	c1.send(sa("ANDROID-c1", "CYAN-1", "Cyan"))
	c2Pos := sa("ANDROID-c2", "CYAN-2", "Cyan")
	c2Pos.Lat += 0.01 // about 1.1 km north
	c2.send(c2Pos)
	red.send(sa("ANDROID-r1", "RED-1", "Red"))
	time.Sleep(300 * time.Millisecond)

	isReply := func(e *cot.Event) bool { return e.Type == "b-t-f" && strings.HasPrefix(e.UID, "GeoChat."+botUID+".") }
	replyText := func(e *cot.Event) string {
		i := strings.Index(e.Detail.XML, "<remarks")
		j := strings.Index(e.Detail.XML, "</remarks>")
		return html.UnescapeString(e.Detail.XML[strings.Index(e.Detail.XML[i:], ">")+i+1 : j])
	}

	// A question: the model gets the asker's context and lookups.
	c1.send(toBot("ANDROID-c1", "CYAN-1", botUID, "HELPER", "who is near? list_devices"))
	r := c1.expect(isReply, "the bot's answer")
	text := replyText(r)
	if !strings.Contains(text, "CYAN-2") || !strings.Contains(text, "1.1 km N") || strings.Contains(text, "RED-1") {
		t.Errorf("answer = %q", text)
	}
	if !strings.Contains(r.Detail.XML, `senderCallsign="HELPER"`) || !strings.Contains(r.Detail.XML, `uid1="ANDROID-c1"`) {
		t.Errorf("reply event = %s", r.Detail.XML)
	}
	req := model.last()
	if !strings.Contains(req.Prompt, "[Context]") || !strings.Contains(req.Prompt, "CYAN-1") || !strings.Contains(req.System, "HELPER") || len(req.Tools) < 5 {
		t.Errorf("request = %+v", req)
	}

	// The conversation is remembered.
	c1.send(toBot("ANDROID-c1", "CYAN-1", botUID, "HELPER", "thanks"))
	c1.expect(isReply, "the second answer")
	if h := model.last().History; len(h) != 2 || h[0].Text != "who is near? list_devices" {
		t.Errorf("history = %+v", h)
	}

	// Red can't use it, even by sending to its UID.
	red.send(toBot("ANDROID-r1", "RED-1", botUID, "HELPER", "hello"))
	if r := red.expect(isReply, "Red's refusal"); !strings.Contains(replyText(r), "isn't available") {
		t.Errorf("red = %q", replyText(r))
	}

	// The hourly limit (3): the third question is the last.
	c1.send(toBot("ANDROID-c1", "CYAN-1", botUID, "HELPER", "and now"))
	c1.expect(isReply, "the third answer")
	c1.send(toBot("ANDROID-c1", "CYAN-1", botUID, "HELPER", "one more"))
	if r := c1.expect(isReply, "the limit"); !strings.Contains(replyText(r), "limit of 3") {
		t.Errorf("limit = %q", replyText(r))
	}

	// The admin sees the questions.
	_, v = call("GET", "/admin/api/ai", nil)
	if rec, _ := v["recent"].([]any); len(rec) != 3 || rec[0].(map[string]any)["question"] != "and now" {
		t.Errorf("recent = %v", v["recent"])
	}

	// Summaries.
	if code, _ := call("POST", "/admin/api/ai/summaries", map[string]any{"hours": 0}); code != 400 {
		t.Errorf("no period = %d", code)
	}
	code, v = call("POST", "/admin/api/ai/summaries", map[string]any{"hours": 4})
	if code != 200 || v["text"] != "SUMMARY: quiet shift." || v["by"] != "admin" {
		t.Fatalf("summary = %d %v", code, v)
	}
	if d := model.last().Prompt; !strings.Contains(d, "DEVICES CONNECTED NOW (3)") || !strings.Contains(d, "CYAN-2") {
		t.Errorf("digest = %s", d)
	}
	if list := a.Store.AISummaries(); len(list) != 1 {
		t.Errorf("summaries = %v", list)
	}
	if code, _ := call("DELETE", "/admin/api/ai/summaries/"+v["id"].(string), nil); code != 204 || len(a.Store.AISummaries()) != 0 {
		t.Errorf("delete = %d", code)
	}

	// Scheduled summaries go to webhooks with "summary" ticked.
	var mu sync.Mutex
	var hooked []map[string]any
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		json.NewDecoder(r.Body).Decode(&m)
		mu.Lock()
		hooked = append(hooked, m)
		mu.Unlock()
	}))
	defer recv.Close()
	a.Web.WebhookClient = recv.Client()
	call("POST", "/admin/api/webhooks", map[string]any{"name": "Ops", "url": recv.URL + "/x", "format": "json", "events": []string{"summary"}})
	call("PUT", "/admin/api/ai", map[string]any{"provider": "anthropic", "summary_every_hours": 4})
	a.Web.CheckAISummary(time.Now().UTC().Add(time.Hour)) // not due yet
	if len(a.Store.AISummaries()) != 0 {
		t.Error("summary before it was due")
	}
	a.Web.CheckAISummary(time.Now().UTC().Add(5 * time.Hour))
	waitFor(t, "scheduled summary webhook", func() bool { mu.Lock(); defer mu.Unlock(); return len(hooked) == 1 })
	mu.Lock()
	if h := hooked[0]; h["event"] != "summary" || !strings.Contains(h["text"].(string), "quiet shift") {
		t.Errorf("webhook = %v", h)
	}
	mu.Unlock()
	if list := a.Store.AISummaries(); len(list) != 1 || list[0].By != "schedule" {
		t.Errorf("scheduled = %v", list)
	}

	// Turning AI off removes the bot from maps.
	call("PUT", "/admin/api/ai", map[string]any{"provider": ""})
	c1.expect(func(e *cot.Event) bool { return e.Type == cot.TypeDelete && strings.Contains(e.Detail.XML, botUID) }, "the bot removed")
	if a.Store.AI().Bot.Enabled {
		t.Error("bot still on")
	}
}
