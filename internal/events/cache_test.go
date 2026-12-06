package events

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// Each answer lives for its own term: lists listsTTL, the calendar calendarTTL; a repeat within
// the term does not reach the source, and expired entries leave memory at the next write.
func TestCachePerEntryTTL(t *testing.T) {
	c, f := newFake(t)
	now := wednesday()
	c.now = func() time.Time { return now }
	ctx := context.Background()
	get := func(url string, ttl time.Duration) {
		t.Helper()
		if _, err := c.fetch(ctx, http.MethodGet, url, nil, ttl); err != nil {
			t.Fatal(err)
		}
	}
	requests := func() int {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.requests)
	}
	get(c.MarketsURL, listsTTL)
	get(c.KulturdatenURL+"/events", calendarTTL)
	now = now.Add(calendarTTL - time.Minute)
	get(c.MarketsURL, listsTTL)
	get(c.KulturdatenURL+"/events", calendarTTL)
	if n := requests(); n != 2 {
		t.Fatalf("within the term: %d requests to the sources, want 2", n)
	}

	now = now.Add(2 * time.Minute) // the calendar has expired, the list has not
	get(c.FestivalsURL, listsTTL)
	c.mu.Lock()
	_, calendar := c.cache["GET "+c.KulturdatenURL+"/events "]
	n := len(c.cache)
	c.mu.Unlock()
	if calendar || n != 2 {
		t.Fatalf("after an hour: calendar in memory %v, %d entries (want the 2 lists)", calendar, n)
	}
	get(c.KulturdatenURL+"/events", calendarTTL)
	get(c.MarketsURL, listsTTL)
	if n := requests(); n != 4 {
		t.Fatalf("after an hour: %d requests, want 4 (festivals and the calendar again)", n)
	}

	now = now.Add(listsTTL)
	get(c.MarketsURL, listsTTL)
	if n := requests(); n != 5 {
		t.Fatalf("after six hours: %d requests, want 5", n)
	}
}
