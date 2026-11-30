package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/ai"
	"github.com/brandongotak/EdgeTAK/internal/chatlog"
	"github.com/brandongotak/EdgeTAK/internal/eventlog"
	"github.com/brandongotak/EdgeTAK/internal/llamacpp"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// AI (Server → AI): a language model the admin chooses (Claude, or a local
// model behind an OpenAI-style API such as Ollama) writes situation
// summaries from the server's records, and answers ATAK users as a chat
// bot contact, looking up only what the user's groups can see. Off until
// configured; nothing is sent to a model before that.

const (
	aiSummaryMaxHours = 72
	aiBotDefaultHour  = 30               // questions per user an hour
	aiBotMemory       = 30 * time.Minute // a conversation is forgotten after this quiet
	aiBotMemoryTurns  = 8
	aiBotTimeout      = 2 * time.Minute
	aiRecentQuestions = 50
	aiWebhookText     = 3000 // characters of a scheduled summary in a webhook

	// aiProviderLocal is the model EdgeTAK runs itself with llama.cpp.
	aiProviderLocal = "local"
	// aiLocalSlower: a local model on a CPU gets this many times longer.
	aiLocalSlower = 4
)

// aiWait is how long to wait for the model: longer for a local one.
func (s *Server) aiWait(d time.Duration) time.Duration {
	if s.Store.AI().Provider == aiProviderLocal {
		return d * aiLocalSlower
	}
	return d
}

type aiState struct {
	mu       sync.Mutex
	asked    map[string][]time.Time    // user -> recent questions, for the hourly limit
	convos   map[string]*aiConvo       // device UID -> conversation
	recent   []aiQuestion              // newest last
	busy     map[string]bool           // device UID -> answering now
	summary  bool                      // a summary is being written
	clientFn func() (ai.Client, error) // tests replace the model
}

type aiConvo struct {
	msgs []ai.Message
	last time.Time
}

// aiQuestion is a question the bot was asked, for the admin's list.
type aiQuestion struct {
	Time     time.Time `json:"time"`
	Callsign string    `json:"callsign"`
	Username string    `json:"username,omitempty"`
	Question string    `json:"question"`
	Answer   string    `json:"answer,omitempty"`
	Error    string    `json:"error,omitempty"`
	Tools    int       `json:"tools,omitempty"`
	Tokens   int64     `json:"tokens,omitempty"`
}

func (s *Server) aiClient() (ai.Client, error) {
	s.aiS.mu.Lock()
	fn := s.aiS.clientFn
	s.aiS.mu.Unlock()
	if fn != nil {
		return fn()
	}
	set := s.Store.AI()
	if set.Provider == "" {
		return nil, errors.New("choose an AI provider on the AI page first")
	}
	if set.Provider == aiProviderLocal {
		if s.LLM == nil {
			return nil, errors.New("the local model isn't available")
		}
		base, key, ok := s.LLM.Endpoint()
		if !ok {
			return nil, errors.New(s.LLM.NotReady())
		}
		// A CPU can take many minutes over a long summary.
		return ai.New(ai.Config{Provider: ai.ProviderOpenAI, APIKey: key, Model: set.Local.Model, BaseURL: base,
			HTTP: &http.Client{Timeout: 30 * time.Minute}})
	}
	return ai.New(ai.Config{Provider: set.Provider, APIKey: set.APIKey, Model: set.Model, BaseURL: set.BaseURL, HTTP: s.AIHTTP})
}

// SetAIClient replaces the model (tests).
func (s *Server) SetAIClient(fn func() (ai.Client, error)) {
	s.aiS.mu.Lock()
	s.aiS.clientFn = fn
	s.aiS.mu.Unlock()
}

func (s *Server) aiView() map[string]any {
	set := s.Store.AI()
	model := set.Model
	if model == "" && set.Provider == ai.ProviderAnthropic {
		model = ai.DefaultAnthropicModel
	}
	bot := set.Bot
	bot.Callsign = s.aiBotCallsign(set.Bot)
	if bot.Groups == nil {
		bot.Groups = []string{}
	}
	if bot.PerHour == 0 {
		bot.PerHour = aiBotDefaultHour
	}
	s.aiS.mu.Lock()
	recent := slices.Clone(s.aiS.recent)
	busy := s.aiS.summary
	s.aiS.mu.Unlock()
	slices.Reverse(recent)
	if recent == nil {
		recent = []aiQuestion{}
	}
	return map[string]any{"provider": set.Provider, "model": model, "base_url": set.BaseURL, "has_key": set.APIKey != "",
		"summary_every_hours": set.SummaryEvery, "summary_last": set.SummaryLast, "bot": bot, "bot_uid": s.aiBotUID(),
		"recent": recent, "summarizing": busy, "cot_history": s.CoTLog != nil && s.CoTLog.Enabled(), "chat_log": s.Chat != nil && s.Chat.Enabled(),
		"default_model": ai.DefaultAnthropicModel, "local": set.Local}
}

func (s *Server) aiRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin/api/ai", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.aiView())
	}))
	mux.HandleFunc("PUT /admin/api/ai", s.admin(s.aiSaveSettings))
	mux.HandleFunc("PUT /admin/api/ai/bot", s.admin(s.aiSaveBot))
	mux.HandleFunc("POST /admin/api/ai/test", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		c, err := s.aiClient()
		if err != nil {
			jsonError(w, http.StatusBadRequest, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), s.aiWait(90*time.Second))
		defer cancel()
		res, err := c.Complete(ctx, ai.Request{System: "You check that a connection works.", Prompt: "Reply with the single word: ready", MaxTokens: 2000})
		if err != nil {
			jsonError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"text": truncate(res.Text, 200), "model": res.Model})
	}))
	mux.HandleFunc("GET /admin/api/ai/summaries", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		writeJSON(w, http.StatusOK, s.Store.AISummaries())
	}))
	mux.HandleFunc("POST /admin/api/ai/summaries", s.admin(func(w http.ResponseWriter, r *http.Request, id *identity) {
		var req struct {
			Hours float64 `json:"hours"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || req.Hours <= 0 || req.Hours > aiSummaryMaxHours {
			jsonError(w, http.StatusBadRequest, fmt.Sprintf("the period is 1 to %d hours", aiSummaryMaxHours))
			return
		}
		to := time.Now().UTC()
		sum, err := s.aiSummarize(r.Context(), to.Add(-time.Duration(req.Hours*float64(time.Hour))), to, id.Username, pickLanguage(r))
		if err != nil {
			jsonError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, sum)
	}))
	mux.HandleFunc("DELETE /admin/api/ai/summaries/{id}", s.admin(func(w http.ResponseWriter, r *http.Request, _ *identity) {
		ok, err := s.Store.DeleteAISummary(r.PathValue("id"))
		if err != nil {
			jsonError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !ok {
			jsonError(w, http.StatusNotFound, "no such summary")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

func (s *Server) aiSaveSettings(w http.ResponseWriter, r *http.Request, id *identity) {
	var req struct {
		Provider     string         `json:"provider"`
		APIKey       *string        `json:"api_key"` // nil keeps the saved key
		Model        string         `json:"model"`
		BaseURL      string         `json:"base_url"`
		SummaryEvery int            `json:"summary_every_hours"`
		Local        *store.AILocal `json:"local"` // nil keeps the saved one
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	req.Model, req.BaseURL = strings.TrimSpace(req.Model), strings.TrimSpace(req.BaseURL)
	switch req.Provider {
	case "", ai.ProviderAnthropic, ai.ProviderOpenAI, aiProviderLocal:
	default:
		jsonError(w, http.StatusBadRequest, "unknown provider")
		return
	}
	if req.BaseURL != "" && !strings.HasPrefix(req.BaseURL, "http://") && !strings.HasPrefix(req.BaseURL, "https://") {
		jsonError(w, http.StatusBadRequest, "the server address starts with http:// or https://")
		return
	}
	if req.Provider == ai.ProviderOpenAI && (req.BaseURL == "" || req.Model == "") {
		jsonError(w, http.StatusBadRequest, "an OpenAI-style server needs its address and a model name")
		return
	}
	if len(req.Model) > 200 || len(req.BaseURL) > 500 {
		jsonError(w, http.StatusBadRequest, "too long")
		return
	}
	if !slices.Contains([]int{0, 1, 2, 4, 6, 8, 12, 24}, req.SummaryEvery) {
		jsonError(w, http.StatusBadRequest, "scheduled summaries are every 1, 2, 4, 6, 8, 12 or 24 hours, or off")
		return
	}
	cur := s.Store.AI()
	local := cur.Local
	if req.Local != nil {
		local = *req.Local
		local.Model = strings.TrimSpace(local.Model)
		if local.Threads < 0 || local.Threads > 256 {
			jsonError(w, http.StatusBadRequest, "threads is 1 to 256, or automatic")
			return
		}
		if !slices.Contains([]int{0, 2048, 4096, 8192, 16384, 32768}, local.Context) {
			jsonError(w, http.StatusBadRequest, "the context is 2048, 4096, 8192, 16384 or 32768 tokens")
			return
		}
	}
	if req.Provider == aiProviderLocal {
		if s.LLM == nil {
			jsonError(w, http.StatusBadRequest, "the local model isn't available")
			return
		}
		if ok, why := llamacpp.Supported(); !ok {
			jsonError(w, http.StatusBadRequest, why)
			return
		}
		if !s.LLM.Installed() {
			jsonError(w, http.StatusBadRequest, "download llama.cpp first")
			return
		}
		if !s.LLM.HasModel(local.Model) {
			jsonError(w, http.StatusBadRequest, "choose a model (add one first)")
			return
		}
		req.Model, req.BaseURL = "", ""
	}
	key := cur.APIKey
	if req.APIKey != nil {
		key = strings.TrimSpace(*req.APIKey)
	}
	if req.Provider != cur.Provider && req.APIKey == nil {
		key = "" // a key belongs to its provider
	}
	if req.Provider == ai.ProviderAnthropic && key == "" {
		jsonError(w, http.StatusBadRequest, "an Anthropic API key is required")
		return
	}
	if err := s.Store.UpdateAI(func(a *store.AISettings) {
		if a.SummaryEvery != req.SummaryEvery {
			a.SummaryLast = time.Now().UTC() // the first scheduled one is a period from now
		}
		a.Provider, a.APIKey, a.Model, a.BaseURL, a.SummaryEvery, a.Local = req.Provider, key, req.Model, req.BaseURL, req.SummaryEvery, local
		if req.Provider == "" {
			a.Bot.Enabled = false
		}
	}); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Provider == "" && cur.Bot.Enabled {
		s.Router.Broadcast(s.aiBotRemoveEvent())
	}
	s.aiLocalApply()
	s.Log.Info("AI settings changed", "admin", id.Username, "provider", req.Provider, "model", req.Model)
	writeJSON(w, http.StatusOK, s.aiView())
}

func (s *Server) aiSaveBot(w http.ResponseWriter, r *http.Request, id *identity) {
	var req store.AIBot
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	req.Callsign = strings.TrimSpace(req.Callsign)
	if len(req.Callsign) > 40 || strings.ContainsAny(req.Callsign, "<>\"&") {
		jsonError(w, http.StatusBadRequest, "the callsign is up to 40 characters, without < > \" &")
		return
	}
	if req.Lat < -90 || req.Lat > 90 || req.Lon < -180 || req.Lon > 180 {
		jsonError(w, http.StatusBadRequest, "latitude must be within ±90 and longitude within ±180")
		return
	}
	if req.Enabled && req.Lat == 0 && req.Lon == 0 {
		jsonError(w, http.StatusBadRequest, "set the bot's position (it appears as a marker on devices)")
		return
	}
	if req.PerHour < 0 || req.PerHour > 1000 {
		jsonError(w, http.StatusBadRequest, "questions an hour is 1 to 1000")
		return
	}
	if req.Enabled && s.Store.AI().Provider == "" {
		jsonError(w, http.StatusBadRequest, "choose an AI provider first")
		return
	}
	req.Groups = cleanGroups(req.Groups)
	was := s.Store.AI().Bot
	if err := s.Store.UpdateAI(func(a *store.AISettings) { a.Bot = req }); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if was.Enabled {
		s.Router.Broadcast(s.aiBotRemoveEvent()) // devices that no longer see it, and a new callsign
	}
	if req.Enabled {
		s.aiBotBroadcast()
	}
	s.Log.Info("AI chat bot changed", "admin", id.Username, "enabled", req.Enabled, "callsign", s.aiBotCallsign(req), "groups", req.Groups)
	writeJSON(w, http.StatusOK, s.aiView())
}

// aiStart runs scheduled summaries and keeps the bot on devices' maps.
func (s *Server) aiStart(ctx context.Context) {
	if s.LLM != nil {
		go s.LLM.Run(ctx)
		s.aiLocalApply()
	}
	s.Router.OnJoin(func(c *router.Client) {
		if ev := s.aiBotPresence(); ev != nil && s.aiBotFor(c) {
			c.Send(ev)
		}
	})
	s.Router.AddHook(s.aiBotHook)
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		n := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if n++; n%5 == 0 {
				s.aiBotBroadcast()
			}
			s.aiScheduledSummary(ctx, time.Now().UTC())
		}
	}()
}

// aiScheduledSummary writes the scheduled summary when one is due and
// sends it to webhooks with "AI summaries" ticked.
func (s *Server) aiScheduledSummary(ctx context.Context, now time.Time) {
	set := s.Store.AI()
	if set.Provider == "" || set.SummaryEvery == 0 {
		return
	}
	every := time.Duration(set.SummaryEvery) * time.Hour
	if !set.SummaryLast.IsZero() && now.Sub(set.SummaryLast) < every {
		return
	}
	s.Store.UpdateAI(func(a *store.AISettings) { a.SummaryLast = now })
	cctx, cancel := context.WithTimeout(ctx, s.aiWait(5*time.Minute))
	defer cancel()
	sum, err := s.aiSummarize(cctx, now.Add(-every), now, "schedule", "en")
	if err != nil {
		s.Log.Warn("scheduled AI summary failed", "err", err)
		return
	}
	text := sum.Text
	if len([]rune(text)) > aiWebhookText {
		text = string([]rune(text)[:aiWebhookText]) + "…\n(The full summary is on the AI page.)"
	}
	s.notify(notice{Kind: "summary", Title: fmt.Sprintf("Situation summary: last %s", plainHours(set.SummaryEvery)), Text: text, Time: now})
}

func plainHours(h int) string {
	if h == 1 {
		return "hour"
	}
	return fmt.Sprintf("%d hours", h)
}

// ---- situation summaries ----

const aiSummarySystem = `You write situation summaries for the people running a TAK (Team Awareness Kit) deployment, from the records of their EdgeTAK server. The records follow as plain text: devices connected now, devices that went offline, emergencies, MEDEVAC requests, field reports, map events and chat messages for the period, and the devices' movements.

Write for a shift handover or an after-action review:
SUMMARY: two or three sentences on what happened and the situation now.
TIMELINE: the notable events in order, each starting with its time (HH:MM UTC).
PEOPLE AND MOVEMENT: who was active, where, and notable movements.
MEDICAL AND EMERGENCIES: emergencies and MEDEVAC requests with their status.
OPEN ITEMS: anything still unresolved or worth watching.

Rules: use only what the records say and never invent people, places or events; leave out a section that has nothing in it; if the records say some data wasn't recorded, mention that once at the end; give positions as MGRS when the records give them; write plain text (section names in capitals, "- " for list items, no Markdown), in the language the records' instructions name.`

// aiSummarize writes and saves a summary of from..to, in the console
// language lang.
func (s *Server) aiSummarize(ctx context.Context, from, to time.Time, by, lang string) (store.AISummary, error) {
	c, err := s.aiClient()
	if err != nil {
		return store.AISummary{}, err
	}
	s.aiS.mu.Lock()
	if s.aiS.summary {
		s.aiS.mu.Unlock()
		return store.AISummary{}, errors.New("a summary is already being written; try again in a minute")
	}
	s.aiS.summary = true
	s.aiS.mu.Unlock()
	defer func() {
		s.aiS.mu.Lock()
		s.aiS.summary = false
		s.aiS.mu.Unlock()
	}()
	digest := s.aiDigest(from, to, lang)
	ctx, cancel := context.WithTimeout(ctx, s.aiWait(5*time.Minute))
	defer cancel()
	res, err := c.Complete(ctx, ai.Request{System: aiSummarySystem, Prompt: digest})
	if err != nil {
		if errors.Is(err, ai.ErrRefused) {
			return store.AISummary{}, errors.New("the model declined to summarize this period")
		}
		return store.AISummary{}, err
	}
	if res.Text == "" {
		return store.AISummary{}, errors.New("the model sent an empty summary")
	}
	sum := store.AISummary{ID: uuid(), Created: time.Now().UTC(), By: by, From: from.UTC(), To: to.UTC(), Text: res.Text,
		Model: res.Model, Tokens: res.InputTokens + res.OutputTokens}
	if err := s.Store.AddAISummary(sum); err != nil {
		return sum, err
	}
	s.Log.Info("AI summary written", "by", by, "hours", to.Sub(from).Hours(), "tokens", sum.Tokens)
	return sum, nil
}

func hm(t time.Time) string { return t.UTC().Format("15:04") }

func fmtPos(lat, lon float64) string {
	if lat == 0 && lon == 0 {
		return "no position"
	}
	return fmt.Sprintf("%s (%.5f, %.5f)", mgrs(lat, lon), lat, lon)
}

// aiDigest is the server's records for from..to, as text for the model.
func (s *Server) aiDigest(from, to time.Time, lang string) string {
	lim := s.aiDigestLimits()
	var b strings.Builder
	fmt.Fprintf(&b, "Server: %s. Period: %s to %s UTC (%s). Write the summary in %s.\n\n", s.Cfg.ServerName,
		from.UTC().Format("2006-01-02 15:04"), to.UTC().Format("2006-01-02 15:04"), to.Sub(from).Round(time.Minute), firstNonEmpty(map[string]string{"es": "Spanish", "fr": "French", "de": "German", "it": "Italian"}[lang], "English"))

	clients := s.Router.Clients()
	fmt.Fprintf(&b, "DEVICES CONNECTED NOW (%d):\n", len(clients))
	for _, c := range clients {
		b.WriteString("- " + s.deviceLine(c, nil) + "\n")
	}
	if off := s.LostContactOffline(); len(off) > 0 {
		b.WriteString("\nDEVICES THAT WENT OFFLINE:\n")
		for _, d := range off {
			how := "connection lost"
			if d.Clean {
				how = "signed off"
			}
			fmt.Fprintf(&b, "- %s (user %s): %s at %s, last at %s\n", d.Callsign, d.Username, how, hm(d.Ended), fmtPos(d.Lat, d.Lon))
		}
	}

	b.WriteString("\nEMERGENCIES:\n")
	n := 0
	for _, e := range s.Store.Emergencies() {
		if e.Started.Before(from) && e.Active() == false && (e.Ended == nil || e.Ended.Before(from)) {
			continue
		}
		state := "active"
		if e.Ended != nil {
			state = "ended " + hm(*e.Ended)
		} else if e.Acked != nil {
			state = "acknowledged by " + e.AckedBy
		}
		fmt.Fprintf(&b, "- %s: %s from %s at %s, %s\n", hm(e.Started), firstNonEmpty(e.Type, "Emergency"), e.Callsign, fmtPos(e.Lat, e.Lon), state)
		n++
	}
	if n == 0 {
		b.WriteString("- none\n")
	}

	b.WriteString("\nMEDEVAC REQUESTS:\n")
	n = 0
	for _, m := range s.Store.Medevacs() {
		if m.Updated.Before(from) && !medevacActive(m) {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s from %s, status %s; %s\n", hm(m.Created), m.Title, m.FromCallsign, m.Status, medevacSummary(m))
		n++
	}
	if n == 0 {
		b.WriteString("- none\n")
	}

	n = 0
	for _, r := range s.Store.Reports() {
		if r.Updated.Before(from) || r.Updated.After(to) {
			continue
		}
		if n == 0 {
			b.WriteString("\nFIELD REPORTS:\n")
		}
		fmt.Fprintf(&b, "- %s: %s %q by %s, importance %s, status %s: %s\n", hm(r.Created), r.Type, r.Title, r.UserCallsign, r.Importance, r.Status,
			truncate(r.UserDescription, 300))
		n++
	}

	if s.CoTLog != nil && s.CoTLog.Enabled() {
		events, total, _ := s.CoTLog.Find(eventlog.Query{Since: from, Until: to, Limit: lim.events}, false)
		fmt.Fprintf(&b, "\nMAP EVENTS (%d", total)
		if total > len(events) {
			fmt.Fprintf(&b, ", the newest %d", len(events))
		}
		b.WriteString("):\n")
		slices.Reverse(events)
		for _, e := range events {
			if strings.HasPrefix(e.Type, "b-t-f") {
				continue // chat is below
			}
			line := fmt.Sprintf("- %s %s %s", hm(time.UnixMilli(e.T)), aiTypeName(e.Type), firstNonEmpty(e.Callsign, e.UID))
			if e.FromCallsign != "" && e.FromCallsign != e.Callsign {
				line += " by " + e.FromCallsign
			}
			if e.HasPos {
				line += " at " + mgrs(e.Lat, e.Lon)
			}
			if e.Remarks != "" {
				line += ": " + truncate(e.Remarks, 200)
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\nMOVEMENT (first and last position report of each device in the period):\n")
		pos, _, _ := s.CoTLog.Find(eventlog.Query{Since: from, Until: to, Types: []string{"a-"}, Positions: true, Limit: 20000}, false)
		type span struct {
			cs          string
			first, last eventlog.Entry
			n           int
		}
		spans := map[string]*span{}
		var order []string
		for i := len(pos) - 1; i >= 0; i-- { // oldest first
			e := pos[i]
			if !e.SA || !e.HasPos {
				continue
			}
			sp := spans[e.UID]
			if sp == nil {
				sp = &span{cs: firstNonEmpty(e.Callsign, e.UID), first: e}
				spans[e.UID] = sp
				order = append(order, e.UID)
			}
			sp.last, sp.n = e, sp.n+1
		}
		for _, uid := range order {
			sp := spans[uid]
			d := distanceMeters(sp.first.Lat, sp.first.Lon, sp.last.Lat, sp.last.Lon)
			fmt.Fprintf(&b, "- %s: %s at %s, %s at %s (%s straight-line)\n", sp.cs, hm(time.UnixMilli(sp.first.T)), mgrs(sp.first.Lat, sp.first.Lon),
				hm(time.UnixMilli(sp.last.T)), mgrs(sp.last.Lat, sp.last.Lon), fmtDistance(d))
		}
		if len(order) == 0 {
			b.WriteString("- none recorded\n")
		}
	} else {
		b.WriteString("\nNote: CoT history is turned off on this server, so map events and movements weren't recorded.\n")
	}

	if s.Chat != nil && s.Chat.Enabled() {
		msgs, total := s.Chat.Find(chatlog.Query{Since: from, Until: to, Limit: lim.chat})
		fmt.Fprintf(&b, "\nCHAT (%d messages", total)
		if total > len(msgs) {
			fmt.Fprintf(&b, ", the newest %d", len(msgs))
		}
		b.WriteString("):\n")
		slices.Reverse(msgs)
		for _, m := range msgs {
			fmt.Fprintf(&b, "- %s [%s] %s: %s\n", hm(m.Time), m.Room, m.FromCallsign, truncate(m.Text, 300))
		}
	} else {
		b.WriteString("\nNote: the chat log is turned off on this server, so chat messages weren't recorded.\n")
	}
	out := b.String()
	if lim.chars > 0 && len(out) > lim.chars {
		cut := strings.LastIndexByte(out[:lim.chars], '\n')
		if cut < 0 {
			cut = lim.chars
		}
		out = out[:cut] + "\n(The records were cut here to fit the local model; some events and chat were left out.)\n"
	}
	return out
}

type digestLimits struct{ events, chat, chars int }

// aiDigestLimits fits the records to the model: a local model's context
// is small (a token is about three characters).
func (s *Server) aiDigestLimits() digestLimits {
	set := s.Store.AI()
	if set.Provider != aiProviderLocal {
		return digestLimits{events: 400, chat: 300}
	}
	ctx := set.Local.Context
	if ctx <= 0 {
		ctx = 8192
	}
	return digestLimits{events: 150, chat: 120, chars: max(2000, (ctx-2500)*3)}
}

// aiTypeName is a CoT type in words, for the model.
func aiTypeName(t string) string {
	switch {
	case t == "t-x-d-d":
		return "deleted"
	case strings.HasPrefix(t, "b-a-o-can"):
		return "emergency cancelled"
	case strings.HasPrefix(t, "b-a-o"), strings.HasPrefix(t, "b-a-g"):
		return "EMERGENCY"
	case strings.HasPrefix(t, "b-r-f-h-c"):
		return "MEDEVAC request"
	case strings.HasPrefix(t, "a-h"):
		return "hostile marker"
	case strings.HasPrefix(t, "a-n"):
		return "neutral marker"
	case strings.HasPrefix(t, "a-u"):
		return "unknown marker"
	case strings.HasPrefix(t, "a-f"):
		return "friendly marker"
	case strings.HasPrefix(t, "b-m-p-s-p-i"), strings.HasPrefix(t, "b-m-p-s-p-loc"):
		return "spot marker"
	case strings.HasPrefix(t, "b-m-r"):
		return "route"
	case strings.HasPrefix(t, "u-d"):
		return "drawing"
	case strings.HasPrefix(t, "b-i-x"):
		return "photo/attachment"
	case strings.HasPrefix(t, "b-f-t"):
		return "file transfer"
	}
	return "event " + t
}

func fmtDistance(m float64) string {
	if m < 1000 {
		return fmt.Sprintf("%.0f m", m)
	}
	return fmt.Sprintf("%.1f km", m/1000)
}

func bearing(lat1, lon1, lat2, lon2 float64) float64 {
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dl := (lon2 - lon1) * math.Pi / 180
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	return math.Mod(math.Atan2(y, x)*180/math.Pi+360, 360)
}

func compass(deg float64) string {
	return []string{"N", "NNE", "NE", "ENE", "E", "ESE", "SE", "SSE", "S", "SSW", "SW", "WSW", "W", "WNW", "NW", "NNW"}[int(math.Round(deg/22.5))%16]
}

// deviceLine describes a connected device; with from, also its distance
// and bearing from that device.
func (s *Server) deviceLine(c *router.Client, from *router.Client) string {
	uid, cs := c.Identity()
	var v clientView
	if sa := c.LastSA(); sa != nil {
		fillSA(&v, sa)
	}
	parts := []string{firstNonEmpty(cs, uid, "(no callsign yet)")}
	if v.Team != "" || v.Role != "" {
		parts = append(parts, strings.TrimSpace(v.Team+" "+v.Role))
	}
	if c.Username != "" {
		parts = append(parts, "user "+c.Username)
	}
	if v.Lat != nil && (*v.Lat != 0 || *v.Lon != 0) {
		p := "at " + mgrs(*v.Lat, *v.Lon)
		if from != nil && from != c {
			if fsa := from.LastSA(); fsa != nil && (fsa.Lat != 0 || fsa.Lon != 0) {
				d := distanceMeters(fsa.Lat, fsa.Lon, *v.Lat, *v.Lon)
				bg := bearing(fsa.Lat, fsa.Lon, *v.Lat, *v.Lon)
				p += fmt.Sprintf(", %s %s (%.0f°) of you", fmtDistance(d), compass(bg), bg)
			}
		}
		parts = append(parts, p)
		if at := c.LastSAAt(); !at.IsZero() {
			parts = append(parts, "position "+ago(at))
		}
	} else {
		parts = append(parts, "no position")
	}
	if v.Speed > 0.5 {
		parts = append(parts, fmt.Sprintf("moving %.0f km/h heading %.0f°", v.Speed*3.6, v.Course))
	}
	if v.Battery != nil && *v.Battery > 0 {
		parts = append(parts, fmt.Sprintf("battery %d%%", *v.Battery))
	}
	if v.Device != "" {
		parts = append(parts, v.Device)
	}
	return strings.Join(parts, ", ")
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	}
	return fmt.Sprintf("%.1f h ago", d.Hours())
}

// CheckAISummary writes the scheduled summary if one is due (tests).
func (s *Server) CheckAISummary(now time.Time) { s.aiScheduledSummary(context.Background(), now) }
