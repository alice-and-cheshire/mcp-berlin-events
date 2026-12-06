// Package events tells what is on in Berlin: Christmas markets, street festivals, exhibitions,
// concerts, events for children and free ones, by voice: three to five items with when and where.
// The sources are structured, free and need no keys:
//   - berlin.de (Senatsverwaltung für Wirtschaft): the "Weihnachtsmärkte" and "Straßen- und
//     Volksfeste" data sets in JSON: dates, opening hours, address, district;
//   - kulturdaten.berlin (Technologiestiftung Berlin for the Senatsverwaltung für Kultur) API v2:
//     district event calendars (museums, libraries, concerts, children) with categories on
//     their "attractions" and the admission price.
//
// Big commercial concerts and clubs are not there: the tool tells the model to look for them
// with web search.
package events

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Source addresses.
const (
	DefaultMarketsURL     = "https://www.berlin.de/sen/web/service/maerkte-feste/weihnachtsmaerkte/index.php/index/all.json?q="
	DefaultFestivalsURL   = "https://www.berlin.de/sen/web/service/maerkte-feste/strassen-volksfeste/index.php/index/all.json?q="
	DefaultKulturdatenURL = "https://api-v2.kulturdaten.berlin/api"
)

// Markets and festivals change every few days: six hours of cache; event calendars: one hour.
// Kulturdaten takes 2–3 seconds per request, so the timeout is longer than a voice turn would
// like, and the tool as a whole is capped anyway (toolTimeout).
const (
	listsTTL       = 6 * time.Hour
	calendarTTL    = time.Hour
	requestTimeout = 6 * time.Second
	// maxSpan: no market or festival runs longer; Winterquartier, the longest, runs 114 days.
	maxSpan = 150 * 24 * time.Hour
)

// Client reads the sources with a cache.
type Client struct {
	HTTP *http.Client
	// The addresses are overridden by tests and by the environment.
	MarketsURL, FestivalsURL, KulturdatenURL string

	mu    sync.Mutex
	cache map[string]cachedBody
	now   func() time.Time // cache clock; nil is the real one (tests set their own)
}

// cachedBody is a source answer valid until until: lists and calendars have different terms.
type cachedBody struct {
	until time.Time
	body  []byte
}

func (c *Client) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// fetch returns the answer body from the cache or the source; body != nil means POST with JSON.
func (c *Client) fetch(ctx context.Context, method, url string, body []byte, ttl time.Duration) ([]byte, error) {
	key := method + " " + url + " " + string(body)
	c.mu.Lock()
	if hit, ok := c.cache[key]; ok && c.clock().Before(hit.until) {
		c.mu.Unlock()
		return hit.body, nil
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; mcp-berlin-events)")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("источник событий не отвечает: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("источник событий не отвечает: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.cache == nil {
		c.cache = map[string]cachedBody{}
	}
	// Cleanup goes by the term of each entry: measuring everything by the lists' term (6 h) kept
	// the calendar (1 h) in memory five times longer than it was good for.
	now := c.clock()
	for k, v := range c.cache {
		if !now.Before(v.until) {
			delete(c.cache, k)
		}
	}
	c.cache[key] = cachedBody{until: now.Add(ttl), body: raw}
	c.mu.Unlock()
	return raw, nil
}

// Event is an event from any source, in one shape.
type Event struct {
	Title string
	// From, To are days (midnight in the home time zone); a one-day event has To == From.
	From, To time.Time
	// Time is the time or opening hours as the source gave them ("16:00", "Fr 16–20 Uhr").
	Time     string
	Place    string
	District string
	// Kinds are the categories: christmas, market, festival, concerts, exhibitions, kids, theater,
	// lectures, walks, free.
	Kinds []string
	Free  bool
	// Source is where it came from: berlin.de or kulturdaten.
	Source string
	key    string
}

// berlinDeEntry is an entry of the berlin.de data sets: markets have name/oeffnungszeiten/plz_ort,
// festivals bezeichnung/zeit/plz.
type berlinDeEntry struct {
	ID              int    `json:"id"`
	Bezirk          string `json:"bezirk"`
	Name            string `json:"name"`
	Bezeichnung     string `json:"bezeichnung"`
	Strasse         string `json:"strasse"`
	Von             string `json:"von"`
	Bis             string `json:"bis"`
	Oeffnungszeiten string `json:"oeffnungszeiten"`
	Zeit            string `json:"zeit"`
	Bemerkungen     string `json:"bemerkungen"`
}

// berlinDe reads markets (kind christmas) or festivals (festival) from berlin.de.
func (c *Client) berlinDe(ctx context.Context, url, kind string, loc *time.Location) ([]Event, error) {
	raw, err := c.fetch(ctx, http.MethodGet, url, nil, listsTTL)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Index []berlinDeEntry `json:"index"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("berlin.de: непонятный ответ: %w", err)
	}
	out := make([]Event, 0, len(doc.Index))
	for _, e := range doc.Index {
		from, err := time.ParseInLocation("02.01.2006", strings.TrimSpace(e.Von), loc)
		if err != nil {
			continue
		}
		to := from
		if t, err := time.ParseInLocation("02.01.2006", strings.TrimSpace(e.Bis), loc); err == nil && !t.Before(from) {
			to = t
		}
		if to.Sub(from) > maxSpan {
			continue // a typo in the year ("10.05.2029" for a three-day festival) would make it run forever
		}
		title := firstNonEmpty(e.Name, e.Bezeichnung)
		hours := firstNonEmpty(e.Oeffnungszeiten, e.Zeit)
		notes := strings.ToLower(e.Bemerkungen)
		ev := Event{
			Title: clean(title), From: from, To: to, Time: oneLine(hours), Place: clean(e.Strasse),
			District: e.Bezirk, Kinds: []string{kind}, Source: "berlin.de", key: fmt.Sprintf("%s-%d", kind, e.ID),
			Free: strings.Contains(notes, "eintritt frei") || strings.Contains(notes, "eintritt ist frei") || strings.Contains(notes, "kostenlos"),
		}
		if kind == kindChristmas {
			ev.Kinds = append(ev.Kinds, kindMarket)
		} else if strings.Contains(strings.ToLower(title), "markt") {
			ev.Kinds = append(ev.Kinds, kindMarket)
		}
		if ev.Free {
			ev.Kinds = append(ev.Kinds, kindFree)
		}
		out = append(out, ev)
	}
	return out, nil
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// clean drops HTML entities (&quot;) and extra spaces.
func clean(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

// oneLine puts opening hours on one line: "Fr 16–20 Uhr; Sa & So 12–20 Uhr".
func oneLine(s string) string {
	var parts []string
	for _, line := range strings.Split(html.UnescapeString(s), "\n") {
		if line = strings.Join(strings.Fields(line), " "); line != "" {
			parts = append(parts, line)
		}
	}
	out := strings.Join(parts, "; ")
	if r := []rune(out); len(r) > 160 {
		out = string(r[:160]) + "…"
	}
	return out
}
