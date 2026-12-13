package client

import (
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"sync"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
)

// Invoker is the small surface needed for paging. It has no management methods.
type Invoker interface {
	Invoke(context.Context, contracts.Invocation) (json.RawMessage, error)
}

// Query makes an invocation from a typed query without converting IDs to numbers.
func Query(id string, input any) (contracts.Invocation, error) {
	raw, err := json.Marshal(input)
	if err != nil || len(raw) > contracts.MaxJSONBytes || len(raw) == 0 || raw[0] != '{' {
		return contracts.Invocation{}, contracts.Fail("INVALID_ARGUMENT", "Expected a bounded query object")
	}
	return contracts.Invocation{Capability: id, Input: raw}, nil
}

const MaxPages = 256

var publicReads = sync.OnceValue(func() map[string]bool {
	out := make(map[string]bool)
	for _, c := range contracts.PublicCapabilities() {
		out[c.ID] = c.IsReadOnly() && c.Delivery == contracts.QueryDelivery
	}
	return out
})

// Only the built-in operation definitions may enable repeated reads. In
// particular a write is rejected before the first call, even if it looks paged.
func readInput(inv contracts.Invocation) (map[string]json.RawMessage, error) {
	c, personal := contracts.PersonalMetadata(inv.Capability)
	if inv.AccountRef != "" || contracts.DeliversContent(inv.Capability) ||
		(personal && (!c.IsReadOnly() || c.Delivery != contracts.QueryDelivery)) ||
		(!personal && !publicReads()[inv.Capability]) {
		return nil, contracts.Fail("INVALID_ARGUMENT", "Expected a data query, not a write, navigation or content reference")
	}
	var input map[string]json.RawMessage
	if len(inv.Input) > contracts.MaxJSONBytes || strictjson.Decode(inv.Input, &input) != nil || input == nil {
		return nil, contracts.Fail("INVALID_ARGUMENT", "Expected a bounded query object")
	}
	return input, nil
}

// ReadPage checks the page envelope, including the continuation pair. Raw
// output retains all source-specific fields, warnings and coverage metadata.
func ReadPage(ctx context.Context, api Invoker, inv contracts.Invocation) (json.RawMessage, string, error) {
	if _, err := readInput(inv); err != nil {
		return nil, "", err
	}
	if ctx.Err() != nil {
		return nil, "", transportError(ctx, ctx.Err())
	}
	raw, err := api.Invoke(ctx, inv)
	if err != nil {
		return nil, "", err
	}
	var p struct {
		SchemaVersion string `json:"schema_version"`
		RequestID     string `json:"request_id"`
		Data          struct {
			Items []json.RawMessage `json:"items"`
		} `json:"data"`
		Meta struct {
			Provider  string          `json:"provider"`
			Coverage  string          `json:"coverage"`
			FetchedAt time.Time       `json:"fetched_at"`
			More      *bool           `json:"has_more"`
			Cursor    json.RawMessage `json:"next_cursor"`
		} `json:"meta"`
	}
	incomplete := contracts.Fail("RESPONSE_INCOMPLETE", "Invalid page or continuation from Bridge")
	if len(raw) > contracts.MaxJSONBytes || strictjson.Decode(raw, &p) != nil ||
		p.SchemaVersion != "1" || p.RequestID == "" || p.Meta.FetchedAt.IsZero() ||
		p.Data.Items == nil || p.Meta.More == nil || p.Meta.Cursor == nil {
		return nil, "", incomplete
	}
	if meta, personal := contracts.PersonalMetadata(inv.Capability); personal && (p.Meta.Provider != meta.Provider || p.Meta.Coverage == "") {
		return nil, "", incomplete
	}
	var next string
	if *p.Meta.More {
		if json.Unmarshal(p.Meta.Cursor, &next) != nil || next == "" || len(next) > 16384 {
			return nil, "", incomplete
		}
	} else if !bytes.Equal(p.Meta.Cursor, []byte("null")) {
		return nil, "", incomplete
	}
	return raw, next, nil
}

// Pages lazily follows a single read. A final non-nil error means the
// preceding pages are partial. Stopping iteration never requests another page.
func Pages(ctx context.Context, api Invoker, inv contracts.Invocation, maxPages int) iter.Seq2[json.RawMessage, error] {
	if len(inv.Input) <= contracts.MaxJSONBytes {
		inv.Input = bytes.Clone(inv.Input)
	}
	return func(yield func(json.RawMessage, error) bool) {
		if maxPages < 1 || maxPages > MaxPages {
			yield(nil, contracts.Fail("INVALID_ARGUMENT", "Page limit must be between 1 and 256"))
			return
		}
		input, err := readInput(inv)
		if err != nil {
			yield(nil, err)
			return
		}
		q := inv
		seen := make(map[string]bool)
		if cursor, ok := input["cursor"]; ok {
			var current string
			if json.Unmarshal(cursor, &current) != nil || current == "" {
				yield(nil, contracts.Fail("INVALID_ARGUMENT", "Invalid initial cursor"))
				return
			}
			seen[current] = true
		}
		for i := 0; i < maxPages; i++ {
			raw, next, err := ReadPage(ctx, api, q)
			if err != nil {
				yield(nil, err)
				return
			}
			if seen[next] {
				yield(nil, contracts.Fail("RESPONSE_INCOMPLETE", "Repeated pagination cursor"))
				return
			}
			if !yield(raw, nil) || next == "" {
				return
			}
			seen[next] = true
			input["cursor"], _ = json.Marshal(next)
			q.Input, err = json.Marshal(input)
			if err != nil {
				yield(nil, contracts.Fail("INVALID_ARGUMENT", "Cannot encode continuation"))
				return
			}
		}
		yield(nil, contracts.Fail("PAGE_LIMIT", "More pages remain; increase the page budget or continue explicitly"))
	}
}

func (c *Client) Pages(ctx context.Context, inv contracts.Invocation, maxPages int) iter.Seq2[json.RawMessage, error] {
	return Pages(ctx, c, inv, maxPages)
}
