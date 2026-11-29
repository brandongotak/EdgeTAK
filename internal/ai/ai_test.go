package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func echoTool(calls *[]string) Tool {
	return Tool{Name: "lookup", Description: "Look up a callsign", Properties: map[string]any{"callsign": map[string]any{"type": "string"}},
		Required: []string{"callsign"}, Run: func(_ context.Context, in json.RawMessage) (string, error) {
			var v struct{ Callsign string }
			json.Unmarshal(in, &v)
			*calls = append(*calls, v.Callsign)
			return v.Callsign + " is 2 km north", nil
		}}
}

// TestAnthropic covers the Claude client against a fake API: the cached
// system prompt, refusal fallbacks, and a tool call before the answer.
func TestAnthropic(t *testing.T) {
	var bodies []map[string]any
	var betas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || (r.Header.Get("X-Api-Key") != "sk-test" && r.Header.Get("Authorization") != "Bearer sk-test") {
			w.WriteHeader(401)
			io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"bad key"}}`)
			return
		}
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		betas = append(betas, r.Header.Get("Anthropic-Beta"))
		w.Header().Set("Content-Type", "application/json")
		if len(bodies) == 1 {
			io.WriteString(w, `{"id":"m1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"tool_use",
				"content":[{"type":"text","text":"Checking."},{"type":"tool_use","id":"tu1","name":"lookup","input":{"callsign":"ALPHA"}}],
				"usage":{"input_tokens":100,"output_tokens":20}}`)
			return
		}
		io.WriteString(w, `{"id":"m2","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn",
			"content":[{"type":"text","text":"ALPHA is 2 km north of you."}],"usage":{"input_tokens":150,"output_tokens":10}}`)
	}))
	defer srv.Close()
	var calls []string
	c, err := New(Config{Provider: ProviderAnthropic, APIKey: "sk-test", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Complete(context.Background(), Request{System: "You help TAK users.", Prompt: "Where is ALPHA?",
		History: []Message{{Role: "user", Text: "hi"}, {Role: "assistant", Text: "Hello."}}, Tools: []Tool{echoTool(&calls)}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "ALPHA is 2 km north of you." || res.ToolCalls != 1 || len(calls) != 1 || calls[0] != "ALPHA" || res.InputTokens != 250 {
		t.Fatalf("result = %+v calls %v", res, calls)
	}
	b := bodies[0]
	sys := b["system"].([]any)[0].(map[string]any)
	if b["model"] != "claude-opus-5-5" || sys["cache_control"] == nil || b["fallbacks"] != "default" || !strings.Contains(betas[0], "server-side-fallback") {
		t.Errorf("request = %v betas %q", b, betas[0])
	}
	if msgs := bodies[1]["messages"].([]any); len(msgs) != 5 { // hi, Hello., question, tool call, tool result
		t.Errorf("second request has %d messages", len(msgs))
	}

	bad, _ := New(Config{Provider: ProviderAnthropic, APIKey: "wrong", BaseURL: srv.URL})
	if _, err := bad.Complete(context.Background(), Request{System: "x", Prompt: "y"}); err == nil || !strings.Contains(err.Error(), "API key") {
		t.Errorf("bad key = %v", err)
	}
	if _, err := New(Config{Provider: ProviderAnthropic}); err == nil {
		t.Error("no key accepted")
	}
}

// TestOpenAI covers the OpenAI-style client (Ollama and the like).
func TestOpenAI(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(404)
			return
		}
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		if len(bodies) == 1 {
			io.WriteString(w, `{"model":"llama3.1:8b","choices":[{"message":{"role":"assistant","content":"","tool_calls":[
				{"id":"c1","type":"function","function":{"name":"lookup","arguments":"{\"callsign\":\"BRAVO\"}"}}]}}]}`)
			return
		}
		io.WriteString(w, `{"model":"llama3.1:8b","choices":[{"message":{"role":"assistant","content":"BRAVO is north."}}],"usage":{"prompt_tokens":9,"completion_tokens":3}}`)
	}))
	defer srv.Close()
	var calls []string
	c, err := New(Config{Provider: ProviderOpenAI, BaseURL: srv.URL + "/v1/", Model: "llama3.1:8b"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Complete(context.Background(), Request{System: "sys", Prompt: "Where is BRAVO?", Tools: []Tool{echoTool(&calls)}})
	if err != nil || res.Text != "BRAVO is north." || len(calls) != 1 || calls[0] != "BRAVO" {
		t.Fatalf("result = %+v %v calls %v", res, err, calls)
	}
	msgs := bodies[1]["messages"].([]any)
	if last := msgs[len(msgs)-1].(map[string]any); last["role"] != "tool" || last["tool_call_id"] != "c1" || last["content"] != "BRAVO is 2 km north" {
		t.Errorf("tool result = %v", last)
	}
	if _, err := New(Config{Provider: ProviderOpenAI, Model: "x"}); err == nil {
		t.Error("no address accepted")
	}
}
