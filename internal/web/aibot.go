package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/brandongotak/EdgeTAK/internal/ai"
	"github.com/brandongotak/EdgeTAK/internal/chatlog"
	"github.com/brandongotak/EdgeTAK/internal/cot"
	"github.com/brandongotak/EdgeTAK/internal/eventlog"
	"github.com/brandongotak/EdgeTAK/internal/router"
	"github.com/brandongotak/EdgeTAK/internal/store"
)

// The AI chat bot: a contact on devices' maps (for the groups the admin
// chose) that answers GeoChat messages. Its tools read the server's live
// state, limited to what the asking device's groups can see; it can't
// change anything.

func (s *Server) aiBotUID() string { return s.senderUID() + "-AI" }

func (s *Server) aiBotCallsign(b store.AIBot) string {
	return firstNonEmpty(strings.TrimSpace(b.Callsign), "EdgeTAK AI")
}

// aiBotFor reports whether device c sees and may use the bot.
func (s *Server) aiBotFor(c *router.Client) bool {
	b := s.Store.AI().Bot
	return watched(store.LostContactSettings{Groups: b.Groups}, deviceGroups(c))
}

func (s *Server) aiBotPresence() *cot.Event {
	set := s.Store.AI()
	if !set.Bot.Enabled || set.Provider == "" {
		return nil
	}
	cs := s.aiBotCallsign(set.Bot)
	ev := cot.NewEvent("a-f-G-U-C", s.aiBotUID(), "h-g-i-g-o", presenceStale)
	ev.Lat, ev.Lon = set.Bot.Lat, set.Bot.Lon
	ev.Detail.Contact = &cot.Contact{Endpoint: "*:-1:stcp", Callsign: cs}
	ev.Detail.Group = &cot.Group{Name: "White", Role: "HQ"}
	ev.Detail.Takv = &cot.Takv{Device: "EdgeTAK AI", Platform: "EdgeTAK", OS: "server", Version: s.Version}
	ev.Detail.XML = `<uid Droid="` + xmlEscape(cs) + `"/><remarks>Ask me about the devices, positions, emergencies and MEDEVAC requests your groups can see.</remarks>`
	return ev
}

func (s *Server) aiBotRemoveEvent() *cot.Event {
	ev := cot.NewEvent(cot.TypeDelete, uuid(), "h-g-i-g-o", 20*time.Second)
	ev.Detail.XML = `<link uid="` + s.aiBotUID() + `" relation="none" type="none"/><__forcedelete/>`
	return ev
}

// aiBotBroadcast sends the bot's contact to the devices that see it.
func (s *Server) aiBotBroadcast() {
	ev := s.aiBotPresence()
	if ev == nil {
		return
	}
	for _, c := range s.Router.Clients() {
		if s.aiBotFor(c) {
			c.Send(ev)
		}
	}
}

// aiBotHook answers GeoChat messages addressed to the bot.
func (s *Server) aiBotHook(src *router.Client, ev *cot.Event) bool {
	if src == nil || ev.Type != "b-t-f" {
		return true
	}
	set := s.Store.AI()
	if !set.Bot.Enabled || set.Provider == "" {
		return true
	}
	me, cs := s.aiBotUID(), s.aiBotCallsign(set.Bot)
	toMe := strings.Contains(ev.Detail.XML, `"`+me+`"`)
	for _, d := range ev.Dests() {
		if d.UID == me || (d.Callsign != "" && d.Callsign == cs) {
			toMe = true
		}
	}
	if !toMe || strings.HasPrefix(ev.UID, "GeoChat."+me+".") {
		return true
	}
	text := chatText(ev)
	uid, callsign := src.Identity()
	if text == "" || uid == "" {
		return true
	}
	if !s.aiBotFor(src) {
		s.aiBotReply(src, "Sorry, this assistant isn't available to your groups.")
		return true
	}
	user := firstNonEmpty(src.Username, uid)
	limit := set.Bot.PerHour
	if limit <= 0 {
		limit = aiBotDefaultHour
	}
	now := time.Now()
	s.aiS.mu.Lock()
	if s.aiS.asked == nil {
		s.aiS.asked, s.aiS.convos, s.aiS.busy = map[string][]time.Time{}, map[string]*aiConvo{}, map[string]bool{}
	}
	recent := slices.DeleteFunc(s.aiS.asked[user], func(t time.Time) bool { return now.Sub(t) > time.Hour })
	over, busy := len(recent) >= limit, s.aiS.busy[uid]
	if !over && !busy {
		recent = append(recent, now)
		s.aiS.busy[uid] = true
	}
	s.aiS.asked[user] = recent
	s.aiS.mu.Unlock()
	switch {
	case over:
		s.aiBotReply(src, fmt.Sprintf("You've reached the limit of %d questions an hour. Try again later.", limit))
		return true
	case busy:
		s.aiBotReply(src, "Still working on your last question; one moment.")
		return true
	}
	go s.aiBotAnswer(src, uid, callsign, text)
	return true
}

const aiBotSystem = `You are %s, an assistant built into the team's TAK server (EdgeTAK). ATAK users message you over GeoChat from the field, often on small screens and under pressure.

Answer in the language the person writes in, in a few short lines of plain text: no Markdown, no tables, no preamble. Use the tools for anything about devices, people, positions, emergencies, MEDEVAC requests or recent activity, and never guess or invent positions, names or events. Give distances in metres or kilometres with a bearing (degrees and compass point) from the person asking, and positions as MGRS. If the tools don't have the answer, say so plainly.

You can only look things up. You can't send messages to others, place or move markers, or change anything on the server; if asked, say so and suggest how the person can do it in ATAK. You only see what the asking person's groups can see.

Each message starts with a [Context] line about the person asking; don't repeat it back unless asked.`

// aiBotAnswer asks the model and replies to the device.
func (s *Server) aiBotAnswer(src *router.Client, uid, callsign, question string) {
	defer func() {
		s.aiS.mu.Lock()
		delete(s.aiS.busy, uid)
		s.aiS.mu.Unlock()
	}()
	q := aiQuestion{Time: time.Now().UTC(), Callsign: callsign, Username: src.Username, Question: truncate(question, 500)}
	var answer string
	c, err := s.aiClient()
	var res ai.Result
	if err == nil {
		s.aiS.mu.Lock()
		var history []ai.Message
		if cv := s.aiS.convos[uid]; cv != nil && time.Since(cv.last) < aiBotMemory {
			history = slices.Clone(cv.msgs)
		}
		s.aiS.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), s.aiWait(aiBotTimeout))
		cs := s.aiBotCallsign(s.Store.AI().Bot)
		res, err = c.Complete(ctx, ai.Request{System: fmt.Sprintf(aiBotSystem, cs), History: history,
			Prompt: s.aiBotContext(src) + "\n\n" + question, Tools: s.aiBotTools(src), MaxTokens: 4000})
		cancel()
	}
	switch {
	case errors.Is(err, ai.ErrRefused):
		answer = "Sorry, I can't help with that."
		q.Error = err.Error()
	case err != nil:
		answer = "Sorry, I couldn't answer just now. Try again in a minute."
		q.Error = err.Error()
		s.Log.Warn("AI chat bot failed", "from", callsign, "err", err)
	case res.Text == "":
		answer = "Sorry, I don't have an answer for that."
	default:
		answer = truncate(res.Text, 2000)
		s.aiS.mu.Lock()
		cv := s.aiS.convos[uid]
		if cv == nil || time.Since(cv.last) >= aiBotMemory {
			cv = &aiConvo{}
			s.aiS.convos[uid] = cv
		}
		cv.msgs = append(cv.msgs, ai.Message{Role: "user", Text: question}, ai.Message{Role: "assistant", Text: answer})
		if len(cv.msgs) > aiBotMemoryTurns*2 {
			cv.msgs = slices.Clone(cv.msgs[len(cv.msgs)-aiBotMemoryTurns*2:])
		}
		cv.last = time.Now()
		s.aiS.mu.Unlock()
	}
	q.Answer, q.Tools, q.Tokens = answer, res.ToolCalls, res.InputTokens+res.OutputTokens
	s.aiS.mu.Lock()
	s.aiS.recent = append(s.aiS.recent, q)
	if len(s.aiS.recent) > aiRecentQuestions {
		s.aiS.recent = slices.Clone(s.aiS.recent[len(s.aiS.recent)-aiRecentQuestions:])
	}
	s.aiS.mu.Unlock()
	s.aiBotReply(src, answer)
}

// aiBotReply sends text from the bot to the device, privately.
func (s *Server) aiBotReply(src *router.Client, text string) {
	uid, cs := src.Identity()
	if uid == "" {
		return
	}
	if p := s.aiBotPresence(); p != nil {
		src.Send(p) // the sender must be a known contact
	}
	botCS := s.aiBotCallsign(s.Store.AI().Bot)
	ev := chatEventFrom(s.aiBotUID(), botCS, uid, firstNonEmpty(cs, uid), text)
	src.Send(ev)
	if s.Chat != nil && s.Chat.Enabled() {
		if m, ok := chatMessage(ev, nil, "AI"); ok {
			m.FromUID, m.FromCallsign, m.Console = s.aiBotUID(), botCS, false
			s.Chat.Record(m)
		}
	}
}

// aiBotContext describes the person asking.
func (s *Server) aiBotContext(src *router.Client) string {
	uid, cs := src.Identity()
	var v clientView
	if sa := src.LastSA(); sa != nil {
		fillSA(&v, sa)
	}
	ctx := fmt.Sprintf("[Context] Time now %s UTC. Asking: %s", time.Now().UTC().Format("2006-01-02 15:04"), firstNonEmpty(cs, uid))
	if v.Team != "" || v.Role != "" {
		ctx += " (" + strings.TrimSpace(v.Team+" "+v.Role) + ")"
	}
	if src.Username != "" {
		ctx += ", user " + src.Username
	}
	if v.Lat != nil && (*v.Lat != 0 || *v.Lon != 0) {
		ctx += ", at " + fmtPos(*v.Lat, *v.Lon)
	} else {
		ctx += ", position unknown"
	}
	return ctx + "."
}

// aiVisible reports whether asker's groups see device c (the router's rule).
func aiVisible(asker, c *router.Client) bool {
	if asker == c {
		return true
	}
	in := asker.InGroups()
	return slices.ContainsFunc(c.OutGroups(), func(g string) bool { return slices.Contains(in, g) })
}

func aiSharesGroups(asker *router.Client, groups []string) bool {
	in := asker.InGroups()
	return slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(in, g) })
}

// aiBotTools are the bot's lookups, limited to what asker can see.
func (s *Server) aiBotTools(asker *router.Client) []ai.Tool {
	visible := func() []*router.Client {
		var out []*router.Client
		for _, c := range s.Router.Clients() {
			if uid, _ := c.Identity(); uid != "" && aiVisible(asker, c) {
				out = append(out, c)
			}
		}
		return out
	}
	visibleUIDs := func() map[string]bool {
		m := map[string]bool{}
		for _, c := range visible() {
			uid, _ := c.Identity()
			m[uid] = true
		}
		return m
	}
	str := func(in json.RawMessage, key string) string {
		var m map[string]any
		json.Unmarshal(in, &m)
		v, _ := m[key].(string)
		return strings.TrimSpace(v)
	}
	num := func(in json.RawMessage, key string, def, lo, hi float64) float64 {
		var m map[string]any
		json.Unmarshal(in, &m)
		v, ok := m[key].(float64)
		if !ok {
			return def
		}
		return max(lo, min(hi, v))
	}
	return []ai.Tool{
		{
			Name:        "list_devices",
			Description: "List the connected devices (people) the user can see, with team, role, position (MGRS), distance and bearing from the user, speed and battery. Optional filter matches callsign, team, role or username.",
			Properties:  map[string]any{"filter": map[string]any{"type": "string", "description": "Text to match, e.g. a team colour, role such as Medic, or part of a callsign"}},
			Run: func(_ context.Context, in json.RawMessage) (string, error) {
				f := strings.ToLower(str(in, "filter"))
				var lines []string
				for _, c := range visible() {
					line := s.deviceLine(c, asker)
					if c == asker {
						line += " (this is the user)"
					}
					if f == "" || strings.Contains(strings.ToLower(line), f) {
						lines = append(lines, "- "+line)
					}
				}
				if len(lines) == 0 {
					return "No matching devices are connected.", nil
				}
				if len(lines) > 100 {
					lines = append(lines[:100], fmt.Sprintf("(and %d more; use a filter)", len(lines)-100))
				}
				return strings.Join(lines, "\n"), nil
			},
		},
		{
			Name:        "find_device",
			Description: "Details of one connected device by callsign (exact or partial): position, distance and bearing from the user, speed, battery.",
			Properties:  map[string]any{"callsign": map[string]any{"type": "string"}},
			Required:    []string{"callsign"},
			Run: func(_ context.Context, in json.RawMessage) (string, error) {
				want := strings.ToLower(str(in, "callsign"))
				if want == "" {
					return "", errors.New("give a callsign")
				}
				var exact, partial []string
				for _, c := range visible() {
					_, cs := c.Identity()
					switch l := strings.ToLower(cs); {
					case l == want:
						exact = append(exact, s.deviceLine(c, asker))
					case strings.Contains(l, want):
						partial = append(partial, s.deviceLine(c, asker))
					}
				}
				if len(exact) > 0 {
					return strings.Join(exact, "\n"), nil
				}
				if len(partial) > 0 {
					return "No exact match; similar callsigns:\n" + strings.Join(partial, "\n"), nil
				}
				return "No connected device the user can see has that callsign.", nil
			},
		},
		{
			Name:        "emergencies",
			Description: "Active emergency alerts (ATAK's emergency button, lost contact) from devices the user can see.",
			Run: func(_ context.Context, _ json.RawMessage) (string, error) {
				vis := visibleUIDs()
				var lines []string
				for _, e := range s.activeEmergencies() {
					if !vis[e.DeviceUID] && !s.aiUserVisible(asker, e.Username) {
						continue
					}
					line := fmt.Sprintf("- %s from %s since %s UTC at %s", firstNonEmpty(e.Type, "Emergency"), e.Callsign, hm(e.Started), fmtPos(e.Lat, e.Lon))
					if fsa := asker.LastSA(); fsa != nil && (fsa.Lat != 0 || fsa.Lon != 0) && (e.Lat != 0 || e.Lon != 0) {
						bg := bearing(fsa.Lat, fsa.Lon, e.Lat, e.Lon)
						line += fmt.Sprintf(", %s %s of the user", fmtDistance(distanceMeters(fsa.Lat, fsa.Lon, e.Lat, e.Lon)), compass(bg))
					}
					if e.Acked != nil {
						line += ", acknowledged by " + e.AckedBy
					}
					lines = append(lines, line)
				}
				if len(lines) == 0 {
					return "No active emergencies.", nil
				}
				return strings.Join(lines, "\n"), nil
			},
		},
		{
			Name:        "medevac_requests",
			Description: "9-line MEDEVAC requests sent to the user's groups, newest first, with status, patients, pick-up site (MGRS) and remarks.",
			Properties:  map[string]any{"include_closed": map[string]any{"type": "boolean", "description": "Also list completed and cancelled requests"}},
			Run: func(_ context.Context, in json.RawMessage) (string, error) {
				var req struct {
					IncludeClosed bool `json:"include_closed"`
				}
				json.Unmarshal(in, &req)
				uid, _ := asker.Identity()
				list := s.Store.Medevacs()
				var lines []string
				for i := len(list) - 1; i >= 0 && len(lines) < 30; i-- {
					m := list[i]
					if (!req.IncludeClosed && !medevacActive(m)) || (m.FromUID != uid && !aiSharesGroups(asker, m.Groups)) {
						continue
					}
					line := fmt.Sprintf("- %s from %s at %s UTC, status %s: %s", m.Title, m.FromCallsign, hm(m.Created), strings.ReplaceAll(m.Status, "_", " "), medevacSummary(m))
					if r := m.Fields["medline_remarks"]; r != "" {
						line += "; remarks: " + truncate(r, 200)
					}
					lines = append(lines, line)
				}
				if len(lines) == 0 {
					return "No MEDEVAC requests.", nil
				}
				return strings.Join(lines, "\n"), nil
			},
		},
		{
			Name:        "recent_activity",
			Description: "Recent map events (markers, emergencies, MEDEVAC requests, routes, deletions) and public chat from devices the user can see.",
			Properties:  map[string]any{"minutes": map[string]any{"type": "integer", "description": "How far back, 5 to 720; default 60"}},
			Run: func(_ context.Context, in json.RawMessage) (string, error) {
				mins := num(in, "minutes", 60, 5, 720)
				since := time.Now().Add(-time.Duration(mins) * time.Minute)
				vis := visibleUIDs()
				uid, _ := asker.Identity()
				var lines []string
				if s.CoTLog != nil && s.CoTLog.Enabled() {
					events, _, _ := s.CoTLog.Find(eventlog.Query{Since: since, Limit: 500}, false)
					for _, e := range events {
						if strings.HasPrefix(e.Type, "b-t-f") || !(vis[e.FromUID] || e.FromUID == uid) {
							continue
						}
						line := fmt.Sprintf("- %s %s %s", hm(time.UnixMilli(e.T)), aiTypeName(e.Type), firstNonEmpty(e.Callsign, e.UID))
						if e.FromCallsign != "" && e.FromCallsign != e.Callsign {
							line += " by " + e.FromCallsign
						}
						if e.HasPos {
							line += " at " + mgrs(e.Lat, e.Lon)
						}
						if e.Remarks != "" {
							line += ": " + truncate(e.Remarks, 150)
						}
						lines = append(lines, line)
						if len(lines) >= 80 {
							break
						}
					}
				} else {
					lines = append(lines, "(Map events aren't recorded on this server.)")
				}
				if s.Chat != nil && s.Chat.Enabled() {
					msgs, _ := s.Chat.Find(chatlog.Query{Since: since, Limit: 200})
					n := 0
					for _, m := range msgs {
						mine := m.FromUID == uid || slices.Contains(m.To, uid)
						if !(m.Kind == "all" && vis[m.FromUID]) && !(m.Kind == "direct" && mine) {
							continue
						}
						if m.FromUID == s.aiBotUID() || slices.Contains(m.To, s.aiBotUID()) {
							continue // conversations with the bot itself
						}
						lines = append(lines, fmt.Sprintf("- %s chat [%s] %s: %s", hm(m.Time), m.Room, m.FromCallsign, truncate(m.Text, 200)))
						if n++; n >= 40 {
							break
						}
					}
				}
				if len(lines) == 0 {
					return "Nothing in that period.", nil
				}
				return "Newest first (times UTC):\n" + strings.Join(lines, "\n"), nil
			},
		},
	}
}

// aiUserVisible reports whether asker's groups share one with the user's.
func (s *Server) aiUserVisible(asker *router.Client, username string) bool {
	if username == "" {
		return false
	}
	u, ok := s.Store.User(username)
	return ok && aiSharesGroups(asker, u.Groups)
}
