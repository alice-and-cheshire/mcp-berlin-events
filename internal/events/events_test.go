package events

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Recordings of real answers from 2026-11-29 (public data; e-mail addresses and organiser names
// of the berlin.de sets removed, attraction descriptions dropped): the berlin.de markets and
// festivals in full, kulturdaten events of 2026-12-05..06 and their attractions.

type fakeSources struct {
	mu       sync.Mutex
	requests []string
	down     map[string]bool
}

func newFake(t *testing.T) (*Client, *fakeSources) {
	t.Helper()
	f := &fakeSources{down: map[string]bool{}}
	files := map[string]string{
		"/markets": "weihnachtsmaerkte.json", "/festivals": "volksfeste.json",
		"/kd/events": "kulturdaten-events.json", "/kd/attractions/search": "kulturdaten-attractions.json",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.String())
		down := f.down[r.URL.Path]
		f.mu.Unlock()
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		raw, err := os.ReadFile("testdata/" + files[r.URL.Path])
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	return &Client{HTTP: srv.Client(), MarketsURL: srv.URL + "/markets", FestivalsURL: srv.URL + "/festivals", KulturdatenURL: srv.URL + "/kd"}, f
}

var berlin = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		panic(err)
	}
	return loc
}()

// Wednesday 2026-12-02: "the weekend" is 12-05..06, as in the calendar recording.
func wednesday() time.Time { return time.Date(2026, 12, 2, 18, 0, 0, 0, berlin) }

func titles(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.When+" "+it.Title+" @ "+it.Where+" ["+it.Kind+"]")
	}
	return out
}

func run(t *testing.T, e *Events, args Args) Result {
	t.Helper()
	res := e.Run(context.Background(), args)
	if !res.Ok {
		t.Fatalf("%+v: %s", args, res.Error)
	}
	return res
}

func TestChristmasMarketsThisWeekend(t *testing.T) {
	api, f := newFake(t)
	e := &Events{API: api, Now: wednesday}
	res := run(t, e, Args{When: "weekend", Category: "christmas"})
	if res.Period != "2026-12-05..2026-12-06" || len(res.Items) != defaultLimit || res.Total < 20 {
		t.Fatalf("weekend markets: %+v", res)
	}
	first := res.Items[0]
	if first.Title != "HEISSA HOLZMARKT WINTERFESTIVAL" || first.When != "06.11–20.12" || first.Where != "Holzmarktstraße 25" ||
		first.District != "Friedrichshain-Kreuzberg" || first.Hours == "" || first.Kind != "рождественский рынок" {
		t.Fatalf("a long market first, with when and where: %+v", first)
	}
	// Long and short ones mixed: the second runs only until this weekend.
	if res.Items[1].When != "29.11–06.12" {
		t.Fatalf("a short one second: %v", titles(res.Items))
	}
	for _, it := range res.Items {
		if strings.Contains(it.District, "Бранденбург") {
			t.Fatalf("Berlin before Brandenburg: %v", titles(res.Items))
		}
	}
	// Christmas markets do not need the berlin.de festivals.
	for _, r := range f.requests {
		if strings.Contains(r, "/festivals") {
			t.Fatalf("festivals fetched for christmas: %v", f.requests)
		}
	}
	// A repeat comes from the cache.
	n := len(f.requests)
	run(t, e, Args{When: "weekend", Category: "christmas"})
	if len(f.requests) != n {
		t.Fatalf("cached: %d → %d requests", n, len(f.requests))
	}
}

func TestEverythingIsMixed(t *testing.T) {
	api, f := newFake(t)
	res := run(t, &Events{API: api, Now: wednesday}, Args{When: "weekend"})
	kinds := map[string]bool{}
	for _, it := range res.Items {
		kinds[it.Kind] = true
	}
	if len(kinds) < 4 || !kinds["рождественский рынок"] {
		t.Fatalf("different kinds, christmas first: %v", titles(res.Items))
	}
	for _, it := range res.Items {
		if strings.Contains(it.Title, "Weinfrühling") {
			t.Fatalf("a three-day May festival with a typo in its year is not on in December: %v", titles(res.Items))
		}
	}
	var events, attractions string
	for _, r := range f.requests {
		switch {
		case strings.Contains(r, "/kd/events"):
			events = r
		case strings.Contains(r, "/kd/attractions"):
			attractions = r
		}
	}
	if !strings.Contains(events, "startDate=2026-12-05") || !strings.Contains(events, "endDate=2026-12-06") || !strings.HasPrefix(attractions, "POST") {
		t.Fatalf("calendar requests: %q %q", events, attractions)
	}
}

func TestCategoriesFromCalendar(t *testing.T) {
	api, _ := newFake(t)
	e := &Events{API: api, Now: wednesday}
	res := run(t, e, Args{When: "2026-12-05", Category: "kids"})
	for _, it := range res.Items {
		if it.When != "05.12" && !strings.HasPrefix(it.When, "05.12") {
			t.Fatalf("one day: %v", titles(res.Items))
		}
	}
	if !slices.ContainsFunc(res.Items, func(it Item) bool {
		return it.Title == "Kamishibai-Vorlesetheater für Kinder ab 3 Jahre" && it.Hours != ""
	}) {
		t.Fatalf("kids: %v", titles(res.Items))
	}
	res = run(t, e, Args{When: "weekend", Category: "concerts", Limit: 20})
	if len(res.Items) != maxLimit {
		t.Fatalf("limit is capped: %d", len(res.Items))
	}
	// An exhibition on both days: one line "05.12–06.12", not two.
	res = run(t, e, Args{When: "weekend", Category: "exhibitions", Query: "Wohnen in Berlin"})
	if len(res.Items) != 1 || res.Items[0].When != "05.12–06.12" {
		t.Fatalf("a daily exhibition once: %v", titles(res.Items))
	}
	res = run(t, e, Args{When: "weekend", Category: "christmas", Query: "Charlottenburg"})
	for _, it := range res.Items {
		if it.District != "Charlottenburg-Wilmersdorf" && !strings.Contains(it.Title+it.Where, "Charlottenburg") {
			t.Fatalf("query by district: %v", titles(res.Items))
		}
	}
	if res := e.Run(context.Background(), Args{Category: "rave"}); res.Ok {
		t.Fatal("unknown category")
	}
}

func TestOneSourceDown(t *testing.T) {
	api, f := newFake(t)
	f.down["/kd/events"] = true
	e := &Events{API: api, Now: wednesday}
	res := run(t, e, Args{When: "weekend"})
	if len(res.Items) == 0 || res.Items[0].Kind != "рождественский рынок" {
		t.Fatalf("berlin.de still answers: %v", titles(res.Items))
	}
	// Nothing answers and nothing is cached.
	api2, f2 := newFake(t)
	f2.down["/kd/events"], f2.down["/markets"], f2.down["/festivals"] = true, true, true
	if res := (&Events{API: api2, Now: wednesday}).Run(context.Background(), Args{When: "weekend"}); res.Ok || !strings.Contains(res.Error, "не отвечает") {
		t.Fatalf("all down: %+v", res)
	}
}

func TestPeriod(t *testing.T) {
	day := func(s string) time.Time {
		d, _ := time.ParseInLocation("2006-01-02", s, berlin)
		return d
	}
	for _, c := range []struct {
		when     string
		now      time.Time
		from, to string
	}{
		{"", wednesday(), "2026-12-02", "2026-12-02"},
		{"tomorrow", wednesday(), "2026-12-03", "2026-12-03"},
		{"weekend", wednesday(), "2026-12-05", "2026-12-06"},
		{"weekend", day("2026-12-05").Add(10 * time.Hour), "2026-12-05", "2026-12-06"},
		{"weekend", day("2026-12-06").Add(10 * time.Hour), "2026-12-06", "2026-12-06"},
		{"week", wednesday(), "2026-12-02", "2026-12-08"},
		{"2026-12-24", wednesday(), "2026-12-24", "2026-12-24"},
		{"2026-12-01..2027-03-01", wednesday(), "2026-12-01", "2026-12-15"},
	} {
		from, to, err := period(c.when, c.now)
		if err != nil || !from.Equal(day(c.from)) || !to.Equal(day(c.to)) {
			t.Errorf("%q at %v: %v..%v %v", c.when, c.now, from, to, err)
		}
	}
	if _, _, err := period("next friday", wednesday()); err == nil {
		t.Error("words are the model's job")
	}
}

func TestClock(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"00:00:00", "00:00:00"}: "", {"00:00:00", "24:00:00"}: "", {"18:00:00", "20:00:00"}: "18:00–20:00",
		{"10:00:00", "00:00:00"}: "10:00", {"11:30:00", ""}: "11:30",
	} {
		if got := clock(in[0], in[1]); got != want {
			t.Errorf("clock(%v) = %q, want %q", in, got, want)
		}
	}
}
