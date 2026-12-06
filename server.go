package main

// server.go builds the MCP server from the configuration: one tool, berlin_events.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/alice-and-cheshire/mcp-berlin-events/internal/events"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// config is what the server reads from the environment (README.md lists the variables).
type config struct {
	// Location is the home time zone (HOME_TIMEZONE): "today" and "the weekend" are its days.
	Location *time.Location
	// Source addresses; empty means the public defaults.
	MarketsURL, FestivalsURL, KulturdatenURL string
	// HTTP is the client for the sources.
	HTTP *http.Client
}

func configFrom(getenv func(string) string) (config, error) {
	c := config{
		MarketsURL:     or(getenv("EVENTS_MARKETS_URL"), events.DefaultMarketsURL),
		FestivalsURL:   or(getenv("EVENTS_FESTIVALS_URL"), events.DefaultFestivalsURL),
		KulturdatenURL: or(getenv("EVENTS_KULTURDATEN_URL"), events.DefaultKulturdatenURL),
	}
	var err error
	tz := or(getenv("HOME_TIMEZONE"), "Europe/Berlin")
	if c.Location, err = time.LoadLocation(tz); err != nil {
		return config{}, fmt.Errorf("HOME_TIMEZONE: %w", err)
	}
	ipv4, err := envBool(getenv, "IPV4_ONLY", false)
	if err != nil {
		return config{}, err
	}
	c.HTTP = httpClient(ipv4)
	return c, nil
}

// newServer builds the MCP server with the berlin_events tool.
func newServer(c config, _ *slog.Logger) *mcp.Server {
	loc := c.Location
	if loc == nil {
		loc = time.Local
	}
	e := &events.Events{
		API: &events.Client{HTTP: c.HTTP, MarketsURL: c.MarketsURL, FestivalsURL: c.FestivalsURL, KulturdatenURL: c.KulturdatenURL},
		Now: func() time.Time { return time.Now().In(loc) },
	}
	s := mcp.NewServer(&mcp.Implementation{Name: name, Title: "Events in Berlin", Version: version}, nil)
	addTool(s, events.ToolName, events.Description, true, func(ctx context.Context, a events.Args) (events.Result, error) {
		return e.Run(ctx, a), nil
	})
	return s
}

// addTool registers a typed tool; the SDK derives the input and output schemas from A and R.
// readOnly is a hint to clients that the tool changes nothing.
func addTool[A, R any](s *mcp.Server, name, description string, readOnly bool, run func(context.Context, A) (R, error)) {
	mcp.AddTool(s, &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}},
		func(ctx context.Context, _ *mcp.CallToolRequest, args A) (*mcp.CallToolResult, R, error) {
			r, err := run(ctx, args)
			return nil, r, err
		})
}
