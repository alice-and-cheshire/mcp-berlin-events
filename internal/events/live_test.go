package events

import (
	"context"
	"os"
	"testing"
)

// EVENTS_LIVE=1 runs against the real berlin.de and kulturdaten.
func TestLive(t *testing.T) {
	if os.Getenv("EVENTS_LIVE") != "1" {
		t.Skip("EVENTS_LIVE=1")
	}
	e := &Events{API: &Client{}}
	for _, c := range []string{"", "christmas", "kids"} {
		res := e.Run(context.Background(), Args{When: "weekend", Category: c})
		if !res.Ok || len(res.Items) == 0 {
			t.Fatalf("%q: %+v", c, res)
		}
		t.Logf("%q (%d): %v", c, res.Total, titles(res.Items))
	}
}
