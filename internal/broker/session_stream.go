package broker

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/storage"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
)

type sessionStream struct {
	*session
	conn        net.Conn
	mu          sync.Mutex
	pending     map[string]storage.Publication
	sdkGreeting bool
}

// MCP accepts string and integer ids. Keep their namespaces separate and
// normalize escaped strings before matching out-of-order responses.
func frameID(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", true
	}
	if len(raw) > 1024 {
		return "", false
	}
	if raw[0] == '"' {
		var id string
		if json.Unmarshal(raw, &id) != nil {
			return "", false
		}
		return "s" + id, true
	}
	var id int64
	if json.Unmarshal(raw, &id) != nil || bytes.Equal(raw, []byte("null")) {
		return "", false
	}
	return "n" + strconv.FormatInt(id, 10), true
}

type frameHeader struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// Discovery and opaque content references depend on the application's full
// view. Ordinary queries depend only on the capability they invoke.
func (f frameHeader) scope(mcp bool) func(string) bool {
	var p struct {
		Name       string `json:"name"`
		Capability string `json:"capability"`
	}
	if json.Unmarshal(f.Params, &p) != nil {
		return nil
	}
	if mcp {
		if f.Method == "tools/call" && p.Name != "" && p.Name != "content_describe" && p.Name != "services_search" && p.Name != "services_describe" {
			return func(cap string) bool { return contracts.MCPToolName(cap) == p.Name }
		}
	} else if f.Method == "agenda" {
		var agenda struct {
			Sources []struct {
				Capability string `json:"capability"`
			} `json:"sources"`
		}
		if json.Unmarshal(f.Params, &agenda) != nil {
			return nil
		}
		selected := make(map[string]bool, len(agenda.Sources))
		for _, src := range agenda.Sources {
			selected[src.Capability] = true
		}
		return func(cap string) bool { return selected[cap] }
	} else if f.Method == "invoke" || f.Method == "page" || f.Method == "content.request" {
		return func(cap string) bool { return cap == p.Capability }
	}
	return nil
}

func (s *sessionStream) begin(line []byte, mcp bool) bool {
	var f frameHeader
	if strictjson.Decode(line, &f) != nil || f.Method == "" {
		return false
	}
	id, ok := frameID(f.ID)
	if !ok || (id == "" && !mcp) {
		return false
	}
	if id == "" {
		_, err := s.api.b.Store.ApplicationID(s.api.token)
		return err == nil
	}
	guard, err := s.api.b.Store.BeginPublication(s.api.token, f.scope(mcp))
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.pending[id]; exists || len(s.pending) >= 8 {
		return false
	}
	s.pending[id] = guard
	return true
}

func (s *sessionStream) feed(reader *bufio.Reader, out io.Writer, mcp bool) {
	var line []byte
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > contracts.MaxJSONBytes+1 {
			return
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			line = append(line, part...)
			continue
		}
		if err != nil {
			return
		}
		if len(line) != 0 {
			part = append(line, part...)
			line = nil
		}
		if !s.begin(part, mcp) {
			return
		}
		_, err = out.Write(part)
		clear(part)
		if err != nil {
			return
		}
	}
}

func (s *sessionStream) Close() error { s.cancel(); return s.conn.Close() }

// Both adapters serialize a complete JSON line per Write. Recheck the
// relevant generations under revocation fences at this final IPC boundary.
func (s *sessionStream) Write(data []byte) (int, error) {
	var header struct {
		ID json.RawMessage `json:"id"`
	}
	if len(data) > 2*contracts.MaxDiscoveryJSONBytes || len(data) == 0 || data[len(data)-1] != '\n' || json.Unmarshal(data, &header) != nil {
		return 0, io.ErrClosedPipe
	}
	id, ok := frameID(header.ID)
	if !ok {
		return 0, io.ErrClosedPipe
	}
	var n int
	send := func() error {
		if err := s.Err(); err != nil {
			return err
		}
		if err := s.conn.SetWriteDeadline(time.Now().Add(ContentWriteTimeout)); err != nil {
			return err
		}
		var err error
		n, err = s.conn.Write(data)
		return err
	}
	if id == "" || id == "n0" && s.sdkGreeting {
		s.sdkGreeting = false
		err := s.api.b.Store.PublishApplication(s.api.token, send)
		return n, err
	}
	s.mu.Lock()
	pending, found := s.pending[id]
	delete(s.pending, id)
	s.mu.Unlock()
	if !found {
		return 0, io.ErrClosedPipe
	}
	err := pending.Publish(s.api.b.Store, s.api.token, send)
	if err != nil {
		s.cancel()
	}
	return n, err
}
