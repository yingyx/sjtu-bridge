package local

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
)

var errBusy = errors.New("broker lock busy")
var ErrStart = errors.New("cannot start the local Broker")

func Lock(dir string) (func(), error) { return lockNamed(dir, "broker.lock") }

// The caller supplies a trusted absolute binary, never a value from the
// connection file, provider or model. Empty means passive.
type Launcher struct {
	Executable string
	Started    atomic.Bool
}

func absent(err error) bool {
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED)
}

// Connect retries only opening the fixed transport, never an HTTP request.
// The second lock serializes starters until the child owns the singleton
// lock and accepts connections. A foreground broker can win the race.
func Connect[T any](ctx context.Context, l *Launcher, endpoint string, open func(context.Context, string) (T, error)) (T, error) {
	dial := func(ctx context.Context) (T, error) { return open(ctx, endpoint) }
	if l == nil || l.Executable == "" {
		return dial(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var zero T
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	conn, err := dial(ctx)
	if !absent(err) {
		return conn, err
	}
	dir, err := DataDir()
	if err != nil || Check(dir) != nil || !filepath.IsAbs(l.Executable) {
		return zero, ErrStart
	}
	return startMissing(ctx, l, dir, dial, spawnBroker)
}

func startMissing[T any](ctx context.Context, l *Launcher, dir string, dial func(context.Context) (T, error), spawn func(string, string) (<-chan struct{}, error)) (T, error) {
	var zero T
	var exited <-chan struct{}
	var held bool
	tick := time.NewTicker(80 * time.Millisecond)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if !held {
			unlock, err := lockNamed(dir, "broker-start.lock")
			if err == nil {
				held = true
				defer unlock()
			} else if !errors.Is(err, errBusy) {
				return zero, ErrStart
			}
		}
		conn, err := dial(ctx)
		if !absent(err) {
			return conn, err
		}
		if held && exited == nil {
			release, err := Lock(dir)
			if err == nil {
				// Recheck under the singleton lock. No running broker can be
				// replaced or killed by a client, including on a startup timeout.
				conn, err := dial(ctx)
				release()
				if !absent(err) {
					return conn, err
				}
				if ctx.Err() != nil {
					return zero, ctx.Err()
				}
				exited, err = spawn(l.Executable, dir)
				if err != nil {
					return zero, ErrStart
				}
				l.Started.Store(true)
			} else if !errors.Is(err, errBusy) {
				return zero, ErrStart
			}
		}
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-exited:
			// A concurrent foreground startup may have claimed the endpoint.
			c, e := dial(ctx)
			if absent(e) {
				return zero, ErrStart
			}
			return c, e
		case <-tick.C:
		}
	}
}

func spawnBroker(executable, dir string) (<-chan struct{}, error) {
	// No shell, connection arguments, inherited stdio or parent cancellation.
	cmd := exec.Command(executable, "broker", "run")
	cmd.Dir = dir
	detachBroker(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	return done, nil
}
