package events

// period.go turns "today", "this weekend", "this week" into days of the home time zone, and
// describes an event for the model.

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var errPeriod = errors.New("when: today|tomorrow|weekend|week|YYYY-MM-DD|YYYY-MM-DD..YYYY-MM-DD")

func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// period returns the first and last day (midnights) of the request. The weekend is the next
// Saturday and Sunday; on a Sunday it is only that day, Saturday is over.
func period(when string, now time.Time) (time.Time, time.Time, error) {
	today := midnight(now)
	switch w := strings.ToLower(strings.TrimSpace(when)); w {
	case "", "today", "сегодня":
		return today, today, nil
	case "tomorrow", "завтра":
		d := today.AddDate(0, 0, 1)
		return d, d, nil
	case "weekend", "выходные":
		switch now.Weekday() {
		case time.Sunday:
			return today, today, nil
		case time.Saturday:
			return today, today.AddDate(0, 0, 1), nil
		}
		sat := today.AddDate(0, 0, int(time.Saturday-now.Weekday()))
		return sat, sat.AddDate(0, 0, 1), nil
	case "week", "неделя":
		return today, today.AddDate(0, 0, 6), nil
	default:
		a, b, isRange := strings.Cut(w, "..")
		from, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(a), now.Location())
		if err != nil {
			return time.Time{}, time.Time{}, errPeriod
		}
		to := from
		if isRange {
			if to, err = time.ParseInLocation("2006-01-02", strings.TrimSpace(b), now.Location()); err != nil || to.Before(from) {
				return time.Time{}, time.Time{}, errPeriod
			}
		}
		if to.Sub(from) > maxRange*24*time.Hour {
			to = from.AddDate(0, 0, maxRange)
		}
		return from, to, nil
	}
}

func describePeriod(from, to time.Time) string {
	if from.Equal(to) {
		return from.Format("2006-01-02")
	}
	return from.Format("2006-01-02") + ".." + to.Format("2006-01-02")
}

// kindNames names a category for the model (in Russian).
var kindNames = map[string]string{
	kindChristmas: "рождественский рынок", kindMarket: "рынок", kindFestival: "праздник",
	kindConcerts: "концерт", kindExhibitions: "выставка", kindKids: "детям", kindTheater: "театр, кино",
	kindLectures: "лекция, чтение", kindWalks: "экскурсия", kindFree: "",
}

func describe(ev Event) Item {
	it := Item{Title: ev.Title, Hours: ev.Time, Where: ev.Place, Free: ev.Free}
	if ev.District != "" && ev.District != "Brandenburg" {
		it.District = ev.District
	} else if ev.District == "Brandenburg" {
		it.District = "Бранденбург, за городом"
	}
	if ev.From.Equal(ev.To) {
		it.When = ev.From.Format("02.01")
	} else {
		it.When = fmt.Sprintf("%s–%s", ev.From.Format("02.01"), ev.To.Format("02.01"))
	}
	for _, k := range ev.Kinds {
		if n := kindNames[k]; n != "" {
			it.Kind = n
			break
		}
	}
	return it
}
