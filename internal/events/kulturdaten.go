package events

// kulturdaten.go reads the district event calendars through the kulturdaten.berlin API. An
// event has no categories, its "attraction" (what is shown) has them, so there are two requests:
// the events of the days, then their attractions in one search by id. The API's own category
// filter (byAttractionTags) does not answer within 40 seconds, so categories are matched here.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// tagKinds maps kulturdaten categories to ours.
var tagKinds = map[string]string{
	"attraction.category.Music":         kindConcerts,
	"attraction.category.Exhibitions":   kindExhibitions,
	"attraction.category.Art":           kindExhibitions,
	"attraction.category.Children":      kindKids,
	"attraction.category.Dance":         kindTheater,
	"attraction.category.Stages":        kindTheater,
	"attraction.category.Lectures":      kindLectures,
	"attraction.category.Walks":         kindWalks,
	"attraction.category.ChristmasTime": kindChristmas,
	"attraction.category.Festivals":     kindFestival,
	"attraction.category.WeeklyMarkets": kindMarket,
}

type kdLabel struct {
	ReferenceID    string            `json:"referenceId"`
	ReferenceLabel map[string]string `json:"referenceLabel"`
}

type kdEvent struct {
	Identifier string `json:"identifier"`
	Schedule   struct {
		StartDate string `json:"startDate"`
		EndDate   string `json:"endDate"`
		StartTime string `json:"startTime"`
		EndTime   string `json:"endTime"`
	} `json:"schedule"`
	Attractions    []kdLabel `json:"attractions"`
	Locations      []kdLabel `json:"locations"`
	ScheduleStatus string    `json:"scheduleStatus"`
	Admission      struct {
		TicketType string `json:"ticketType"`
	} `json:"admission"`
}

type kdAttraction struct {
	Identifier string            `json:"identifier"`
	Title      map[string]string `json:"title"`
	Tags       []string          `json:"tags"`
}

// maxCalendar is events per request: the API returns at most 500, a weekend has about 200.
const maxCalendar = 500

// calendar returns the events of the days from..to.
func (c *Client) calendar(ctx context.Context, from, to time.Time) ([]Event, error) {
	base := strings.TrimRight(or(c.KulturdatenURL, DefaultKulturdatenURL), "/")
	url := fmt.Sprintf("%s/events?page=1&pageSize=%d&startDate=%s&endDate=%s", base, maxCalendar,
		from.Format("2006-01-02"), to.Format("2006-01-02"))
	raw, err := c.fetch(ctx, http.MethodGet, url, nil, calendarTTL)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data struct {
			Events []kdEvent `json:"events"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("kulturdaten: непонятный ответ: %w", err)
	}
	ids := map[string]bool{}
	var list []string
	for _, e := range doc.Data.Events {
		for _, a := range e.Attractions {
			if !ids[a.ReferenceID] {
				ids[a.ReferenceID] = true
				list = append(list, a.ReferenceID)
			}
		}
	}
	attractions := map[string]kdAttraction{}
	if len(list) > 0 {
		// Events without categories are still useful ("what is on today?"), so a failure of this
		// request does not fail the whole answer.
		attractions, _ = c.attractions(ctx, base, list)
	}
	out := make([]Event, 0, len(doc.Data.Events))
	for _, e := range doc.Data.Events {
		if e.ScheduleStatus == "event.cancelled" || e.ScheduleStatus == "event.postponed" {
			continue
		}
		if ev, ok := kdToEvent(e, attractions, from.Location()); ok {
			out = append(out, ev)
		}
	}
	return out, nil
}

func (c *Client) attractions(ctx context.Context, base string, ids []string) (map[string]kdAttraction, error) {
	body, err := json.Marshal(map[string]any{"searchFilter": map[string]any{"identifier": map[string]any{"$in": ids}}})
	if err != nil {
		return nil, err
	}
	raw, err := c.fetch(ctx, http.MethodPost, fmt.Sprintf("%s/attractions/search?page=1&pageSize=%d", base, maxCalendar), body, calendarTTL)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Data struct {
			Attractions []kdAttraction `json:"attractions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	out := make(map[string]kdAttraction, len(doc.Data.Attractions))
	for _, a := range doc.Data.Attractions {
		out[a.Identifier] = a
	}
	return out, nil
}

func label(l []kdLabel) (string, string) {
	if len(l) == 0 {
		return "", ""
	}
	return l[0].ReferenceID, firstNonEmpty(l[0].ReferenceLabel["de"], l[0].ReferenceLabel["en"])
}

func kdToEvent(e kdEvent, attractions map[string]kdAttraction, loc *time.Location) (Event, bool) {
	from, err := time.ParseInLocation("2006-01-02", e.Schedule.StartDate, loc)
	if err != nil {
		return Event{}, false
	}
	to := from
	if t, err := time.ParseInLocation("2006-01-02", e.Schedule.EndDate, loc); err == nil && !t.Before(from) {
		to = t
	}
	attrID, title := label(e.Attractions)
	_, place := label(e.Locations)
	if a, ok := attractions[attrID]; ok && title == "" {
		title = firstNonEmpty(a.Title["de"], a.Title["en"])
	}
	if strings.TrimSpace(title) == "" {
		return Event{}, false
	}
	ev := Event{Title: clean(title), From: from, To: to, Place: clean(place), Source: "kulturdaten", key: "kd-" + attrID}
	if attrID == "" {
		ev.key = "kd-" + e.Identifier
	}
	ev.Time = clock(e.Schedule.StartTime, e.Schedule.EndTime)
	seen := map[string]bool{}
	for _, tag := range attractions[attrID].Tags {
		if k := tagKinds[tag]; k != "" && !seen[k] {
			seen[k] = true
			ev.Kinds = append(ev.Kinds, k)
		}
	}
	if e.Admission.TicketType == "ticketType.freeOfCharge" {
		ev.Free = true
		ev.Kinds = append(ev.Kinds, kindFree)
	}
	return ev, true
}

// clock formats "18:00–20:00"; midnight at both ends is an all-day event, without a time.
func clock(start, end string) string {
	short := func(s string) string {
		if len(s) >= 5 {
			return s[:5]
		}
		return s
	}
	s, e := short(start), short(end)
	switch {
	case s == "" || (s == "00:00" && (e == "00:00" || e == "24:00" || e == "")):
		return ""
	case e == "" || e == "00:00" || e == "24:00" || e == s:
		return s
	}
	return s + "–" + e
}
