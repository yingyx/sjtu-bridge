// Package link is the client side of the local MCP handoff. Keep the launcher
// independent of the application catalog, HTTP server, Engine and MCP runtime.
package link

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yingyx/sjtu-bridge/internal/local/peer"
	"github.com/yingyx/sjtu-bridge/internal/strictjson"
)

const Upgrade = "sjtu-mcp-v1"
const Accepted = "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + Upgrade + "\r\n\r\n"

var ErrConnection = errors.New("application connection is unavailable or unsafe")
var ErrSession = errors.New("local Broker session unavailable")

// Load checks the fixed endpoint before sending any application credentials.
func Load(path string) (endpoint, token string, err error) {
	if !filepath.IsAbs(path) || peer.Check(filepath.Dir(path)) != nil || peer.Check(path) != nil {
		return "", "", ErrConnection
	}
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 4096 {
		return "", "", ErrConnection
	}
	f, e := os.Open(path)
	if e != nil {
		return "", "", ErrConnection
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 4097))
	defer clear(b)
	var c struct {
		Version  int    `json:"version"`
		Endpoint string `json:"endpoint"`
		Token    string `json:"token"`
	}
	var fields map[string]json.RawMessage
	endpoint, epErr := peer.Endpoint()
	if e != nil || len(b) > 4096 || strictjson.Decode(b, &fields) != nil || len(fields) != 3 ||
		json.Unmarshal(b, &c) != nil || epErr != nil || c.Endpoint != endpoint || c.Version != 1 || len(c.Token) != 64 {
		return "", "", ErrConnection
	}
	var decoded [32]byte
	if _, e = hex.Decode(decoded[:], []byte(c.Token)); e != nil {
		return "", "", ErrConnection
	}
	return endpoint, c.Token, nil
}

func ValidFocus(focus string) bool {
	return focus == "" || focus == "agenda" || focus == "study"
}

// Relay owns one host's streams for the lifetime of the process. The only
// bytes written to stdout come from the upgraded connection, never HTTP.
func Relay(ctx context.Context, in io.Reader, out io.Writer, path, focus string) error {
	if !ValidFocus(focus) {
		return errors.New("invalid MCP focus")
	}
	endpoint, token, err := Load(path)
	if err != nil {
		return err
	}
	dial, cancel := context.WithTimeout(ctx, 5*time.Second)
	conn, err := peer.Dial(dial, endpoint)
	cancel()
	if err != nil {
		return ErrSession
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if conn.SetDeadline(time.Now().Add(5*time.Second)) != nil {
		return ErrSession
	}
	request := "GET /v1/mcp HTTP/1.1\r\nHost: bridge.local\r\nConnection: Upgrade\r\nUpgrade: " + Upgrade + "\r\nX-Sjtu-Focus: " + focus + "\r\nAuthorization: Bearer " + token + "\r\n\r\n"
	if _, err = io.WriteString(conn, request); err != nil {
		return ErrSession
	}
	var ack [len(Accepted)]byte
	if _, err = io.ReadFull(conn, ack[:]); err != nil || string(ack[:]) != Accepted || conn.SetDeadline(time.Time{}) != nil {
		return ErrSession
	}
	done := make(chan error, 2)
	copyStream := func(dst io.Writer, src io.Reader) { _, e := io.Copy(dst, src); done <- e }
	go copyStream(conn, in)
	go copyStream(out, conn)
	select {
	case err := <-done:
		if err != nil {
			return ErrSession
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
