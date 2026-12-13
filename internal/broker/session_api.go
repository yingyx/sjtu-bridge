package broker

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/engine"
	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

// sessionAPI deliberately exposes only the operations in a connected client.
// Both adapters use the same Engine, limits and mandatory audit as direct IPC.
type sessionAPI struct {
	b          *Broker
	token, app string
}

func (a sessionAPI) observe(start time.Time, op string, err error) {
	event := storage.AuditEvent{Operation: op, ClientID: a.app, RequestID: local.Random(), Decision: "allow", Code: "OK", ElapsedMS: time.Since(start).Milliseconds()}
	if err != nil {
		safe := engine.Safe(err).(*contracts.Error)
		if safe.RequestID != "" {
			return
		}
		event.Code, event.Decision = safe.Code, "deny"
	}
	_ = a.b.Engine.Audit.Write(event)
}

func (a sessionAPI) Capabilities(ctx context.Context) (caps []contracts.Capability, err error) {
	start := time.Now()
	err = a.b.discover(a.token, func(c []contracts.Capability) error { caps = c; return ctx.Err() })
	a.observe(start, "discover", err)
	return caps, engine.Safe(err)
}

func (a sessionAPI) Invoke(ctx context.Context, q contracts.Invocation) (raw json.RawMessage, err error) {
	start := time.Now()
	err = a.b.invoke(ctx, a.token, q, func(data []byte) error { raw = bytes.Clone(data); return ctx.Err() })
	if _, private := contracts.PersonalMetadata(q.Capability); !private {
		a.observe(start, "invoke.public", err)
	} else if err != nil {
		a.observe(start, "invoke.private", err)
	}
	return raw, engine.Safe(err)
}

func (a sessionAPI) RequestContent(ctx context.Context, q contracts.Invocation) (contracts.ContentDescriptor, error) {
	return client.RequestContent(ctx, a, q)
}

func (a sessionAPI) DescribeContent(ctx context.Context, ref string) (d contracts.ContentDescriptor, err error) {
	start := time.Now()
	err = a.b.Content.Describe(ctx, a.token, contracts.ContentRequest{Ref: ref}, func(raw []byte) error {
		if json.Unmarshal(raw, &d) != nil || !d.Valid() || d.Ref != ref {
			return contracts.Fail("RESPONSE_INCOMPLETE", "Invalid content descriptor")
		}
		return ctx.Err()
	})
	if err != nil {
		a.observe(start, "content.describe", err)
	}
	return d, engine.Safe(err)
}

func (a sessionAPI) ReadContentChunk(ctx context.Context, q contracts.ContentReadRequest) (data []byte, err error) {
	start := time.Now()
	err = a.b.Content.Read(ctx, a.token, q, func(_ contracts.ContentDescriptor, raw []byte) error { data = bytes.Clone(raw); return ctx.Err() })
	if err != nil {
		a.observe(start, "content.read", err)
	}
	return data, engine.Safe(err)
}
