# mcp-berlin-events

An [MCP](https://modelcontextprotocol.io) server that tells what is on in Berlin, made for a voice
assistant: Christmas markets, street festivals (Volksfeste), exhibitions, concerts, events for
children and free events today, tomorrow, at the weekend or this week, three to five items with
when and where.

The server came out of [Cheshire](https://github.com/alice-and-cheshire/cheshire), a voice
assistant for Yandex Station speakers, where it was a built-in integration.

## Sources

Structured, free, no keys:

- [berlin.de](https://www.berlin.de/sen/web/service/maerkte-feste/) (Senatsverwaltung für
  Wirtschaft): the "Weihnachtsmärkte" and "Straßen- und Volksfeste" data sets: dates, opening
  hours, address, district. Cached for six hours.
- [kulturdaten.berlin](https://kulturdaten.berlin) API v2: the district event calendars (museums,
  libraries, concerts, children), with categories and admission. Cached for an hour.

Big commercial concerts and clubs are not in these sources; the tool's answer tells the model to
use web search for them.

## Tool

One tool, `berlin_events`. Its description, argument docs and answers are **in Russian**: they are
written for a Russian-speaking voice assistant and the model reads them as they are.

| Argument | Meaning |
|---|---|
| `when` | `today` (default), `tomorrow`, `weekend` (the next Saturday and Sunday), `week` (seven days), a date `YYYY-MM-DD` or a range `YYYY-MM-DD..YYYY-MM-DD` (at most 14 days) |
| `category` | `christmas`, `markets`, `festivals`, `concerts`, `exhibitions`, `kids`, `theater`, `lectures`, `walks`, `free`; empty means everything, mixed |
| `query` | a word to match in the title, place or district (`Pankow`, `Gendarmenmarkt`) |
| `limit` | how many items (default 5, max 8) |

The answer is `{ok, period, items: [{title, when, hours, where, district, kind, free}], total,
note, error}`. Failures are answers with `ok: false` and `error` (in Russian), not protocol errors.
The tool is read-only; a call takes at most nine seconds, and if one source is down the others
still answer.

## Run

```sh
go run . -http :8090                  # Streamable HTTP on http://localhost:8090/mcp
go run .                              # stdio
```

`GET /healthz` answers `ok` without a token. With Docker:

```sh
docker build -t mcp-berlin-events .
docker run --rm -p 8090:8090 mcp-berlin-events -http :8090
```

`make test` runs gofmt, vet and the tests; `make image REGISTRY=registry.example.lan` builds a
linux/amd64 image and pushes it as `:latest` and `:<date>`.

## Configuration

Environment variables, none required:

| Variable | Default | Meaning |
|---|---|---|
| `BERLIN_EVENTS_MCP_TOKEN` | empty | Bearer token HTTP clients must send (`Authorization: Bearer …`); empty means no check |
| `HOME_TIMEZONE` | `Europe/Berlin` | the time zone of "today" and "the weekend" |
| `EVENTS_MARKETS_URL` | the berlin.de Weihnachtsmärkte JSON | source override |
| `EVENTS_FESTIVALS_URL` | the berlin.de Straßen- und Volksfeste JSON | source override |
| `EVENTS_KULTURDATEN_URL` | `https://api-v2.kulturdaten.berlin/api` | source override |
| `IPV4_ONLY` | `false` | dial the sources over IPv4 only (for networks where IPv6 resolves but does not route) |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` (JSON on stderr); also the `-log-level` flag |

The live test against the real sources: `EVENTS_LIVE=1 go test ./internal/events -run Live -v`.

## License

MIT, see [LICENSE](LICENSE). The test recordings in `internal/events/testdata` are public data of
berlin.de and kulturdaten.berlin, with contact addresses and organiser names removed.
