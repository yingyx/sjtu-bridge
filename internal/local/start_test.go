package local

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentLaunchWaitsForOneBroker(t *testing.T) {
	d := t.TempDir()
	if err := Protect(d); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	var starts atomic.Int32
	var ready atomic.Bool
	dial := func(context.Context) (bool, error) {
		if ready.Load() {
			return true, nil
		}
		return false, os.ErrNotExist
	}
	spawn := func(string, string) (<-chan struct{}, error) {
		starts.Add(1)
		time.AfterFunc(30*time.Millisecond, func() { ready.Store(true) })
		return make(chan struct{}), nil
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, err := startMissing(ctx, &Launcher{}, d, dial, spawn); err != nil || !ok {
				t.Errorf("connect: %v", err)
			}
		}()
	}
	wg.Wait()
	if starts.Load() != 1 {
		t.Fatalf("launched %d processes", starts.Load())
	}
}

func TestNoLaunchOnDenialOrActiveLock(t *testing.T) {
	d := t.TempDir()
	if err := Protect(d); err != nil {
		t.Fatal(err)
	}
	unlock, err := Lock(d)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	spawn := func(string, string) (<-chan struct{}, error) { t.Fatal("unexpected process"); return nil, ErrStart }
	for _, tc := range []struct{ in, want error }{{os.ErrPermission, os.ErrPermission}, {os.ErrNotExist, context.DeadlineExceeded}} {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		_, err := startMissing(ctx, &Launcher{}, d, func(context.Context) (bool, error) { return false, tc.in }, spawn)
		cancel()
		if !errors.Is(err, tc.want) {
			t.Fatal(err)
		}
	}
}
