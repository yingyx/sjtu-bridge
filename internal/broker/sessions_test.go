package broker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

func TestPrivateSDKHandoff(t *testing.T) {
	h := setup(t)
	// Keep Unix socket names below the platform path limit.
	if runtime.GOOS != "windows" {
		dir, err := os.MkdirTemp("/tmp", "sjtu-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(dir)
		h.b.Endpoint = filepath.Join(dir, "broker.sock")
	}
	proof := []byte(local.Random())
	q := map[string][]byte{"proof": proof}
	for _, token := range []string{"", h.b.Owner} {
		if w := request(h.b, http.MethodPost, "/v1/sdk/attach", token, q); w.Code == http.StatusOK {
			t.Fatal("non-application attached")
		}
	}
	open := func() (string, net.Conn) {
		t.Helper()
		w := request(h.b, http.MethodPost, "/v1/sdk/attach", h.a, q)
		var v struct{ Endpoint string }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Endpoint == "" ||
			bytes.Contains(w.Body.Bytes(), proof) || bytes.Contains(w.Body.Bytes(), []byte(h.a)) {
			t.Fatal("expected only private stream address")
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		c, err := local.Dial(ctx, v.Endpoint)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetDeadline(time.Now().Add(3 * time.Second))
		buf := make([]byte, 32)
		if _, err = io.ReadFull(c, buf); err != nil || !bytes.Equal(buf, proof[:32]) {
			t.Fatal("missing server proof", err)
		}
		return v.Endpoint, c
	}
	endpoint, c := open()
	if _, err := c.Write(proof[:32]); err != nil {
		t.Fatal(err)
	}
	assertClosed := func(c net.Conn) {
		t.Helper()
		n, err := c.Read(make([]byte, 1024))
		if n != 0 || err == nil || os.IsTimeout(err) {
			t.Fatal("expected stream to be closed", n, err)
		}
	}
	assertClosed(c)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if again, err := local.Dial(ctx, endpoint); err == nil {
		again.Close()
		t.Fatal("replayed one-use endpoint")
	}
	_, c = open()
	if _, err := c.Write(proof[32:]); err != nil {
		t.Fatal(err)
	}
	var hello struct{ Result struct{ Mode string } }
	if err := json.NewDecoder(c).Decode(&hello); err != nil || hello.Result.Mode != "connected" {
		t.Fatal("no connected greeting", err)
	}
	// Both an idle SDK and an incomplete handoff must drain on Broker shutdown.
	_, pending := open()
	h.b.Close()
	assertClosed(c)
	assertClosed(pending)
}

func TestSessionRejectsStaleAndAmbiguousFrames(t *testing.T) {
	h := setup(t)
	s, err := h.b.reserve(h.a)
	if err != nil {
		t.Fatal(err)
	}
	defer s.release()
	stream := &sessionStream{session: s, pending: make(map[string]storage.Publication)}
	call := []byte(`{"jsonrpc":"2.0","method":"tools/call","id":"x","params":{"name":"` + contracts.MCPToolName(contracts.AssignmentsCapability) + `"}}`)
	if !stream.begin(call, true) || stream.begin([]byte(`{"method":"tools/list","id":"\u0078"}`), true) ||
		stream.begin([]byte(`{"method":"tools/list","id":"a","id":"b"}`), true) {
		t.Fatal("ambiguous request id accepted")
	}
	if !stream.begin([]byte(`{"v":1,"method":"agenda","id":1,"params":{"sources":[{"capability":"`+contracts.AssignmentsCapability+`"}]}}`), false) {
		t.Fatal("missing agenda guard")
	}
	other, err := h.b.Store.BeginPublication(h.bToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.b.Manage(t.Context(), AdminRequest{Action: "grant_revoke", GrantID: h.grantID("a", contracts.AssignmentsCapability)})
	if err != nil {
		t.Fatal(err)
	}
	for _, guard := range stream.pending {
		err = guard.Publish(h.b.Store, h.a, func() error { t.Fatal("stale response published"); return nil })
		mustCode(t, err, "PERMISSION_DENIED")
	}
	if err := other.Publish(h.b.Store, h.bToken, func() error { return nil }); err != nil {
		t.Fatal("unrelated app invalidated", err)
	}
}
