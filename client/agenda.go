package client

import (
	"context"
	"encoding/json"

	"github.com/yingyx/sjtu-bridge/contracts"
)

// AgendaSeries groups the original envelopes in the same order as the
// requested sources. An empty items array is a successful empty page.
type AgendaSeries struct {
	Capability string            `json:"capability"`
	Pages      []json.RawMessage `json:"pages"`
}

// Agenda reads explicit sources from their first pages. This is a client-side
// collection, not an atomic upstream snapshot. It never expands grants, merges
// accounts, calculates class times or replaces previously saved app data.
func (c *Client) Agenda(ctx context.Context, sources []contracts.Invocation, maxPages int) ([]AgendaSeries, error) {
	return CollectAgenda(ctx, c, sources, maxPages)
}

// CollectAgenda returns no data on any source failure, incomplete pagination,
// or budget violation. For larger exports stream Pages into app-owned staging.
func CollectAgenda(ctx context.Context, api Invoker, sources []contracts.Invocation, maxPages int) ([]AgendaSeries, error) {
	if len(sources) == 0 || len(sources) > 32 || maxPages < len(sources) || maxPages > MaxPages {
		return nil, contracts.Fail("INVALID_ARGUMENT", "Specify 1-32 agenda sources and a total page budget up to 256")
	}
	for _, q := range sources {
		input, err := readInput(q)
		if err != nil || !contracts.AgendaSource(q.Capability) || input["cursor"] != nil {
			return nil, contracts.Fail("INVALID_ARGUMENT", "An agenda source must start at the first page of a schedule or task query")
		}
	}
	out := make([]AgendaSeries, 0, len(sources))
	bytesLeft := contracts.MaxDiscoveryJSONBytes
	for _, q := range sources {
		if maxPages == 0 {
			return nil, contracts.Fail("PAGE_LIMIT", "Not enough pages to complete all agenda sources")
		}
		s := AgendaSeries{Capability: q.Capability}
		for raw, err := range Pages(ctx, api, q, maxPages) {
			if err != nil {
				return nil, err
			}
			var page struct {
				Meta struct {
					Unavailable  []string           `json:"unavailable_modules"`
					Stale        *bool              `json:"stale"`
					Sources      []contracts.Source `json:"sources"`
					Completeness string             `json:"completeness"`
				} `json:"meta"`
			}
			if json.Unmarshal(raw, &page) != nil || len(page.Meta.Unavailable) > 0 || (page.Meta.Stale != nil && *page.Meta.Stale) || (page.Meta.Completeness != "" && page.Meta.Completeness != "complete") {
				return nil, contracts.Fail("RESPONSE_INCOMPLETE", "An agenda source is stale or incomplete")
			}
			if publicReads()[q.Capability] {
				if page.Meta.Completeness != "complete" || page.Meta.Stale == nil || len(page.Meta.Sources) == 0 {
					return nil, contracts.Fail("RESPONSE_INCOMPLETE", "Missing public agenda coverage")
				}
				for _, src := range page.Meta.Sources {
					if src.Provider == "" || src.Status != "ok" || src.Coverage == "" {
						return nil, contracts.Fail("RESPONSE_INCOMPLETE", "Public agenda source unavailable")
					}
				}
			}
			bytesLeft -= len(raw)
			if bytesLeft < 0 {
				return nil, contracts.Fail("RESPONSE_TOO_LARGE", "Agenda exceeds 1 MiB; use streaming pages")
			}
			maxPages--
			s.Pages = append(s.Pages, raw)
		}
		out = append(out, s)
	}
	if ctx.Err() != nil {
		return nil, transportError(ctx, ctx.Err())
	}
	return out, nil
}

func typedPage[T any](ctx context.Context, c *Client, id string, q any) (T, error) {
	var zero, result T
	inv, err := Query(id, q)
	if err != nil {
		return zero, err
	}
	raw, _, err := ReadPage(ctx, c, inv)
	if err != nil {
		return zero, err
	}
	if json.Unmarshal(raw, &result) != nil {
		return zero, contracts.Fail("RESPONSE_INCOMPLETE", "Invalid typed Bridge response")
	}
	return result, nil
}

func (c *Client) Timetable(ctx context.Context, q contracts.CampusQuery) (contracts.CampusResponse, error) {
	return typedPage[contracts.CampusResponse](ctx, c, contracts.TimetableCapability, q)
}
func (c *Client) Exams(ctx context.Context, q contracts.CampusQuery) (contracts.CampusResponse, error) {
	return typedPage[contracts.CampusResponse](ctx, c, contracts.ExamsCapability, q)
}
func (c *Client) Terms(ctx context.Context, q contracts.CampusQuery) (contracts.CampusResponse, error) {
	return typedPage[contracts.CampusResponse](ctx, c, contracts.TimetableTermsCapability, q)
}
func (c *Client) CalendarEvents(ctx context.Context, q contracts.CampusQuery) (contracts.CampusResponse, error) {
	return typedPage[contracts.CampusResponse](ctx, c, contracts.CalendarEventsCapability, q)
}
func (c *Client) Registrations(ctx context.Context, q contracts.CampusQuery) (contracts.CampusResponse, error) {
	return typedPage[contracts.CampusResponse](ctx, c, contracts.ActivityRegistrationsCapability, q)
}
func (c *Client) Courses(ctx context.Context, q contracts.CanvasQuery) (contracts.CanvasResponse, error) {
	return typedPage[contracts.CanvasResponse](ctx, c, "canvas.courses.list", q)
}
func (c *Client) CanvasTodo(ctx context.Context, q contracts.CanvasQuery) (contracts.CanvasResponse, error) {
	return typedPage[contracts.CanvasResponse](ctx, c, "canvas.todo.list", q)
}
