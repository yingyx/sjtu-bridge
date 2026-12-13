// Package sdkstdio implements the bounded SDK stream protocol. Public sessions
// use inherited pipes. Connected sessions run on a private Broker stream.
package sdkstdio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/yingyx/sjtu-bridge/bridge"
	"github.com/yingyx/sjtu-bridge/client"
	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/servicecatalog"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
)

const (
	version     = 1
	maxResponse = contracts.MaxDiscoveryJSONBytes + 8192
)

type API interface {
	client.Invoker
	Capabilities(context.Context) ([]contracts.Capability, error)
}
type contentAPI interface {
	RequestContent(context.Context, contracts.Invocation) (contracts.ContentDescriptor, error)
	DescribeContent(context.Context, string) (contracts.ContentDescriptor, error)
	ReadContentChunk(context.Context, contracts.ContentReadRequest) ([]byte, error)
}
type publicAPI struct{ engine *bridge.Engine }

func (a publicAPI) Capabilities(context.Context) ([]contracts.Capability, error) {
	return a.engine.Capabilities(), nil
}
func (a publicAPI) Invoke(ctx context.Context, q contracts.Invocation) (json.RawMessage, error) {
	if _, private := contracts.PersonalMetadata(q.Capability); private {
		return nil, contracts.Fail("PERMISSION_DENIED", "Personal queries require an application connection")
	}
	result, err := a.engine.Invoke(ctx, q)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

type request struct {
	Version int             `json:"v"`
	ID      int64           `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}
type response struct {
	Version int              `json:"v"`
	ID      int64            `json:"id"`
	Result  any              `json:"result,omitempty"`
	Error   *contracts.Error `json:"error,omitempty"`
}

func send(out io.Writer, id int64, result any, err error) error {
	r := response{Version: version, ID: id, Result: result}
	if err != nil {
		r.Result = nil
		if !errors.As(err, &r.Error) {
			r.Error = contracts.Fail("BROKER_UNAVAILABLE", "Bridge request failed")
		}
	}
	raw, e := json.Marshal(r)
	if e != nil || len(raw) > maxResponse {
		raw, _ = json.Marshal(response{Version: version, ID: id, Error: contracts.Fail("RESPONSE_TOO_LARGE", "SDK response exceeds its byte limit")})
	}
	raw = append(raw, '\n')
	defer clear(raw)
	if n, e := out.Write(raw); e != nil || n != len(raw) {
		return contracts.Fail("RESPONSE_INCOMPLETE", "SDK output interrupted")
	}
	return nil
}

// Attach uses the trusted local client only for startup. No token or proof
// appears on stdout, in command arguments, or in a diagnostic.
func Attach(ctx context.Context, in io.Reader, out io.Writer, path string) error {
	var proof [64]byte
	defer clear(proof[:])
	if _, err := io.ReadFull(in, proof[:]); err != nil {
		return send(out, 0, nil, contracts.Fail("INVALID_ARGUMENT", "Incomplete session proof"))
	}
	c, err := client.Open(path)
	if err != nil {
		return send(out, 0, nil, err)
	}
	defer c.Close()
	endpoint, err := c.AttachSDK(ctx, proof[:])
	return send(out, 0, map[string]string{"endpoint": endpoint}, err)
}

func Serve(ctx context.Context, in io.Reader, out io.Writer, connection string, public bool) error {
	if !public || connection != "" {
		return send(out, 0, nil, contracts.Fail("CLIENT_UNAUTHORIZED", "Use sdk attach for connected sessions or select --public"))
	}
	e, err := bridge.New(bridge.Options{})
	if err != nil {
		return send(out, 0, nil, err)
	}
	defer e.Close()
	return run(ctx, in, out, publicAPI{e}, "public")
}

func ServeConnected(ctx context.Context, in io.Reader, out io.Writer, api API) error {
	return run(ctx, in, out, api, "connected")
}

// The next request is read only after publication of the prior response.
// Truncated lines, ambiguous envelopes and reused IDs cannot dispatch work.
func run(ctx context.Context, in io.Reader, out io.Writer, api API, mode string) error {
	if err := send(out, 0, map[string]string{"mode": mode}, nil); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(in, contracts.MaxJSONBytes+1)
	for id := int64(1); ; id++ {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) && len(line) == 0 {
			return nil
		}
		if err != nil || len(line) > contracts.MaxJSONBytes+1 {
			clear(line)
			return send(out, id, nil, contracts.Fail("INVALID_ARGUMENT", "SDK request truncated or larger than 256 KiB"))
		}
		var q request
		if !decode(line, &q) || q.Version != version || q.ID != id || q.Method == "" {
			clear(line)
			return send(out, id, nil, contracts.Fail("INVALID_ARGUMENT", "Invalid SDK frame version, sequence or format"))
		}
		clear(line)
		if ctx.Err() != nil {
			return send(out, id, nil, contracts.Fail("CANCELED", "Session canceled"))
		}
		call, cancel := context.WithTimeout(ctx, 25*time.Second)
		result, err := dispatch(call, api, q)
		cancel()
		clear(q.Params)
		if err = send(out, id, result, err); err != nil {
			return err
		}
	}
}

func decode(raw []byte, target any) bool {
	var obj map[string]json.RawMessage
	if strictjson.Decode(raw, &obj) != nil || obj == nil {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(target) == nil
}

func dispatch(ctx context.Context, api API, q request) (any, error) {
	bad := contracts.Fail("INVALID_ARGUMENT", "Unsupported SDK method or invalid parameters")
	switch q.Method {
	case "capabilities":
		var f struct {
			Query     string `json:"query,omitempty"`
			Category  string `json:"category,omitempty"`
			TaskGroup string `json:"task_group,omitempty"`
			Service   string `json:"service,omitempty"`
		}
		if !decode(q.Params, &f) {
			return nil, bad
		}
		caps, err := api.Capabilities(ctx)
		if err != nil {
			return nil, err
		}
		return contracts.FilterCapabilities(caps, contracts.CapabilityFilter{Query: f.Query, Category: f.Category, TaskGroup: f.TaskGroup, Service: f.Service})
	case "services":
		var filter contracts.ServiceFilter
		if !decode(q.Params, &filter) {
			return nil, bad
		}
		caps, err := api.Capabilities(ctx)
		if err != nil {
			return nil, err
		}
		return servicecatalog.Search(caps, filter)
	case "service":
		var query struct {
			ID string `json:"id"`
		}
		if !decode(q.Params, &query) || query.ID == "" {
			return nil, bad
		}
		caps, err := api.Capabilities(ctx)
		if err != nil {
			return nil, err
		}
		return servicecatalog.Describe(caps, query.ID)
	case "invoke", "page", "content.request":
		var inv contracts.Invocation
		if !decode(q.Params, &inv) || inv.Capability == "" || inv.AccountRef != "" || len(inv.Input) == 0 || inv.Input[0] != '{' {
			return nil, bad
		}
		switch q.Method {
		case "invoke":
			return api.Invoke(ctx, inv)
		case "page":
			raw, _, err := client.ReadPage(ctx, api, inv)
			return raw, err
		default:
			c, ok := api.(contentAPI)
			if !ok {
				return nil, needsConnection()
			}
			return c.RequestContent(ctx, inv)
		}
	case "prepare":
		var params struct {
			Requests []contracts.Invocation `json:"requests"`
		}
		if !decode(q.Params, &params) {
			return nil, bad
		}
		caps, err := api.Capabilities(ctx)
		if err != nil {
			return nil, err
		}
		return client.BindReads(caps, params.Requests)
	case "agenda":
		var p struct {
			Sources  []contracts.Invocation `json:"sources"`
			MaxPages int                    `json:"max_pages"`
		}
		if !decode(q.Params, &p) {
			return nil, bad
		}
		return client.CollectAgenda(ctx, api, p.Sources, p.MaxPages)
	case "content.describe", "content.read":
		c, ok := api.(contentAPI)
		if !ok {
			return nil, needsConnection()
		}
		if q.Method == "content.describe" {
			var p contracts.ContentRequest
			if !decode(q.Params, &p) || !p.Valid() {
				return nil, bad
			}
			return c.DescribeContent(ctx, p.Ref)
		}
		var p contracts.ContentReadRequest
		if !decode(q.Params, &p) || !p.Valid() {
			return nil, bad
		}
		b, err := c.ReadContentChunk(ctx, p)
		if err != nil {
			return nil, err
		}
		if b == nil {
			b = []byte{}
		}
		return struct {
			Data []byte `json:"data"`
		}{b}, nil
	default:
		return nil, bad
	}
}

func needsConnection() error {
	return contracts.Fail("PERMISSION_DENIED", "Content access requires an application connection")
}
