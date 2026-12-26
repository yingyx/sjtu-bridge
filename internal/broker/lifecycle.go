package broker

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/yingyx/sjtu-bridge/internal/local"
	"github.com/yingyx/sjtu-bridge/internal/storage"
)

// Diagnostic only. The kernel lock remains the sole liveness authority.
// A missing end record is evidence of an unclean stop, not proof of a crash.
type runRecord struct {
	Started            time.Time  `json:"started_at"`
	Ended              *time.Time `json:"ended_at,omitempty"`
	Result             string     `json:"result"`
	PreviousUnfinished bool       `json:"previous_unfinished"`
	serving            bool
	path               string
	audit              *storage.Audit
}

func unfinished(path string) bool {
	if local.Check(path) != nil {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1025))
	var prior runRecord
	return err == nil && len(raw) <= 1024 && json.Unmarshal(raw, &prior) == nil && !prior.Started.IsZero() && prior.Ended == nil && prior.Result == "running"
}

func beginRun(dir string, audit *storage.Audit) *runRecord {
	path := filepath.Join(dir, "broker-run.json")
	r := &runRecord{Started: time.Now().UTC(), Result: "running", PreviousUnfinished: unfinished(path), path: path, audit: audit}
	code := "STARTING"
	if r.PreviousUnfinished {
		code = "PREVIOUS_UNFINISHED"
	}
	r.record("broker.start", code)
	return r
}

func (r *runRecord) finish(err error) {
	now := time.Now().UTC()
	r.Ended = &now
	r.Result = "SHUTDOWN"
	if err != nil {
		r.Result = "START_FAILED"
		if r.serving {
			r.Result = "SERVE_FAILED"
		}
	}
	r.record("broker.stop", r.Result)
}

func (r *runRecord) record(op, code string) {
	raw, _ := json.Marshal(r)
	decision := "allow"
	if local.Atomic(r.path, raw) != nil {
		code = "LIFECYCLE_RECORD_FAILED"
		decision = "error"
	}
	if r.Result == "START_FAILED" || r.Result == "SERVE_FAILED" {
		decision = "error"
	}
	_ = r.audit.Write(storage.AuditEvent{Operation: op, Code: code, Decision: decision, RequestID: local.Random(), ElapsedMS: time.Since(r.Started).Milliseconds()})
}
