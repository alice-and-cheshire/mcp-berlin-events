package events

// tool.go is the berlin_events tool: which days, which categories, which sources to ask, and
// what of the findings to read out: a few, varied, with when and where.
//
// The tool's description, argument docs and answers are in Russian: they are the contract with
// a Russian-speaking voice assistant, and the model reads them as they are.

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// ToolName is the tool's name as the model sees it.
const ToolName = "berlin_events"

// Event categories.
const (
	kindChristmas   = "christmas"
	kindMarket      = "market"
	kindFestival    = "festival"
	kindConcerts    = "concerts"
	kindExhibitions = "exhibitions"
	kindKids        = "kids"
	kindTheater     = "theater"
	kindLectures    = "lectures"
	kindWalks       = "walks"
	kindFree        = "free"
)

// By voice people listen to three to five items; eight is the ceiling when they ask for more.
const (
	defaultLimit = 5
	maxLimit     = 8
	// maxRange: "for the next month" the district calendars return thousands, useless by voice.
	maxRange = 14
	// toolTimeout caps the whole call.
	toolTimeout = 9 * time.Second
)

// Events is the tool on top of Client.
type Events struct {
	API *Client
	// Now is the home clock; nil means the process clock.
	Now func() time.Time
}

// Args is the model's request.
type Args struct {
	When     string `json:"when,omitempty" jsonschema:"today (по умолчанию), tomorrow, weekend (ближайшие суббота и воскресенье), week (семь дней), дата YYYY-MM-DD или промежуток YYYY-MM-DD..YYYY-MM-DD."`
	Category string `json:"category,omitempty" jsonschema:"christmas (рождественские рынки), markets (рынки), festivals (уличные праздники), concerts, exhibitions, kids (детям), theater (театр и кино), lectures, walks (экскурсии), free (бесплатное). Пусто — всё вперемешку."`
	Query    string `json:"query,omitempty" jsonschema:"Слово для поиска по названию, месту или району (Pankow, Charlottenburg, Gendarmenmarkt)."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Сколько пунктов (по умолчанию 5, максимум 8)."`
}

// Item is an event for the model.
type Item struct {
	Title string `json:"title"`
	// When is "05.12–06.12" or "05.12"; Hours are opening hours or the time.
	When     string `json:"when"`
	Hours    string `json:"hours,omitempty"`
	Where    string `json:"where,omitempty"`
	District string `json:"district,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Free     bool   `json:"free,omitempty"`
}

// Result is the answer to the model.
type Result struct {
	Ok     bool   `json:"ok"`
	Period string `json:"period,omitempty"`
	Items  []Item `json:"items,omitempty"`
	// Total is how many were found: "and twenty more".
	Total int    `json:"total,omitempty"`
	Note  string `json:"note,omitempty"`
	Error string `json:"error,omitempty"`
}

// note tells the model what the sources lack and where to look for it.
const note = "Источники — berlin.de (рынки, праздники) и районные календари kulturdaten.berlin; " +
	"больших концертов, клубов и коммерческих площадок там нет — о них ищи через web_search. " +
	"Читай коротко: название, когда, где."

// Description is what the model reads about the tool (the schemas come from Args and Result).
const Description = "Что происходит в Берлине: рождественские рынки, уличные праздники, выставки, концерты, " +
	"детские и бесплатные события на сегодня, завтра, выходные или неделю. «Какие рождественские рынки в " +
	"выходные?» → when=weekend, category=christmas; «куда сходить с детьми сегодня?» → category=kids. " +
	"Назови три-пять пунктов: что, когда, где."

func (e *Events) clock() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// categories maps what the model asks for to our categories.
var categories = map[string]string{
	"": "", "all": "", "christmas": kindChristmas, "christmas_markets": kindChristmas, "weihnachtsmarkt": kindChristmas,
	"markets": kindMarket, "market": kindMarket, "festivals": kindFestival, "festival": kindFestival,
	"concerts": kindConcerts, "music": kindConcerts, "exhibitions": kindExhibitions, "museums": kindExhibitions,
	"kids": kindKids, "children": kindKids, "family": kindKids, "theater": kindTheater, "cinema": kindTheater,
	"lectures": kindLectures, "walks": kindWalks, "tours": kindWalks, "free": kindFree,
}

// Run executes the model's request. Failures are answers (Result.Error), not Go errors.
func (e *Events) Run(ctx context.Context, args Args) Result {
	if e.API == nil {
		return Result{Error: "события не настроены"}
	}
	now := e.clock()
	from, to, err := period(args.When, now)
	if err != nil {
		return Result{Error: err.Error()}
	}
	kind, ok := categories[strings.ToLower(strings.TrimSpace(args.Category))]
	if !ok {
		return Result{Error: "category: christmas|markets|festivals|concerts|exhibitions|kids|theater|lectures|walks|free"}
	}
	limit := args.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	limit = min(limit, maxLimit)

	// The calendar is two requests in a row of 2–3 s each; a voice turn will not wait longer, and
	// then what has arrived is enough.
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	all, failed := e.gather(ctx, kind, from, to)
	if len(all) == 0 && failed != nil {
		return Result{Error: failed.Error()}
	}
	var found []Event
	for _, ev := range all {
		if overlaps(ev, from, to) && (kind == "" || slices.Contains(ev.Kinds, kind)) && matches(ev, args.Query) {
			found = append(found, ev)
		}
	}
	found = dedupe(found)
	res := Result{Ok: true, Period: describePeriod(from, to), Total: len(found), Note: note}
	for _, ev := range pick(found, kind, limit) {
		res.Items = append(res.Items, describe(ev))
	}
	if len(res.Items) == 0 {
		res.Note = "ничего не нашлось. " + note
	}
	return res
}

// gather asks the sources this category needs, at once. It fails only when none answered.
func (e *Events) gather(ctx context.Context, kind string, from, to time.Time) ([]Event, error) {
	loc := from.Location()
	type job func(context.Context) ([]Event, error)
	var jobs []job
	if kind == "" || kind == kindChristmas || kind == kindMarket || kind == kindFree {
		jobs = append(jobs, func(ctx context.Context) ([]Event, error) {
			return e.API.berlinDe(ctx, or(e.API.MarketsURL, DefaultMarketsURL), kindChristmas, loc)
		})
	}
	if kind == "" || kind == kindFestival || kind == kindMarket || kind == kindFree {
		jobs = append(jobs, func(ctx context.Context) ([]Event, error) {
			return e.API.berlinDe(ctx, or(e.API.FestivalsURL, DefaultFestivalsURL), kindFestival, loc)
		})
	}
	// The calendars are always needed: they have Christmas concerts and children's fairs too.
	jobs = append(jobs, func(ctx context.Context) ([]Event, error) { return e.API.calendar(ctx, from, to) })
	results := make([][]Event, len(jobs))
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Go(func() { results[i], errs[i] = j(ctx) })
	}
	wg.Wait()
	var all []Event
	for _, r := range results {
		all = append(all, r...)
	}
	return all, errors.Join(errs...)
}

func overlaps(ev Event, from, to time.Time) bool {
	return !ev.To.Before(from) && !ev.From.After(to)
}

func matches(ev Event, q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	hay := strings.ToLower(ev.Title + " " + ev.Place + " " + ev.District)
	for _, w := range strings.Fields(q) {
		if !strings.Contains(hay, w) {
			return false
		}
	}
	return true
}

// dedupe: the calendar lists an exhibition once per day; keep one, with the first and last day.
func dedupe(list []Event) []Event {
	byKey := map[string]int{}
	var out []Event
	for _, ev := range list {
		if i, ok := byKey[ev.key]; ok && ev.key != "" {
			if ev.From.Before(out[i].From) {
				out[i].From = ev.From
			}
			if ev.To.After(out[i].To) {
				out[i].To = ev.To
			}
			continue
		}
		byKey[ev.key] = len(out)
		out = append(out, ev)
	}
	return out
}

// pick chooses what to read out. Berlin before Brandenburg; without a category, round-robin over
// categories, so it is not five exhibitions in a row; markets mix big ones (running for weeks)
// and short ones (only these days).
func pick(list []Event, kind string, limit int) []Event {
	sort.SliceStable(list, func(i, j int) bool {
		bi, bj := list[i].District == "Brandenburg", list[j].District == "Brandenburg"
		if bi != bj {
			return bj
		}
		if !list[i].From.Equal(list[j].From) {
			return list[i].From.Before(list[j].From)
		}
		return list[i].Time < list[j].Time
	})
	buckets := map[string][]Event{}
	var order []string
	for _, ev := range list {
		b := bucket(ev, kind)
		if _, ok := buckets[b]; !ok {
			order = append(order, b)
		}
		buckets[b] = append(buckets[b], ev)
	}
	// Christmas and festivals first: that is what people ask about in December.
	sort.SliceStable(order, func(i, j int) bool { return rank(order[i]) < rank(order[j]) })
	var out []Event
	for len(out) < limit {
		added := false
		for _, b := range order {
			if len(buckets[b]) == 0 || len(out) >= limit {
				continue
			}
			out = append(out, buckets[b][0])
			buckets[b] = buckets[b][1:]
			added = true
		}
		if !added {
			break
		}
	}
	return out
}

// bucket is the category to alternate by. Within one category markets split into long and short.
func bucket(ev Event, kind string) string {
	if kind == kindChristmas || kind == kindMarket {
		if ev.To.Sub(ev.From) >= 14*24*time.Hour {
			return "long"
		}
		return "short"
	}
	if kind != "" {
		return kind
	}
	if len(ev.Kinds) == 0 {
		return "other"
	}
	return ev.Kinds[0]
}

func rank(b string) int {
	switch b {
	case kindChristmas, "long":
		return 0
	case kindFestival, "short":
		return 1
	case "other", kindFree:
		return 3
	}
	return 2
}
