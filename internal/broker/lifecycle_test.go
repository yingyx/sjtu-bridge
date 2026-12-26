package broker

import (
	"path/filepath"
	"testing"

	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

func TestLifecycleUnfinishedRun(t *testing.T) {
	dir := t.TempDir()
	if err := local.Protect(dir); err != nil {
		t.Fatal(err)
	}
	a := &storage.Audit{Path: filepath.Join(dir, "audit.jsonl")}
	first := beginRun(dir, a)
	if first.PreviousUnfinished {
		t.Fatal("no prior run")
	}
	next := beginRun(dir, a)
	if !next.PreviousUnfinished {
		t.Fatal("missing end ignored")
	}
	next.finish(nil)
	if unfinished(next.path) {
		t.Fatal("clean shutdown reported as interruption")
	}
}
