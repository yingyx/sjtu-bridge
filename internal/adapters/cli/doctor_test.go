package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorRedirectedConnection(t *testing.T) {
	// A redirected sandbox directory does not establish an expired grant.
	t.Setenv("LOCALAPPDATA", filepath.Join(t.TempDir(), "PRIVATE_SANDBOX"))
	for _, test := range []struct{ path, code string }{
		{filepath.Join(os.Getenv("LOCALAPPDATA"), "SJTUBridgeApps", "app", "connection.json"), "CONNECTION_NOT_FOUND"},
		{t.TempDir(), "CONNECTION_UNSAFE"},
		{"PRIVATE_RELATIVE", "CONNECTION_PATH_INVALID"},
	} {
		var out, diag bytes.Buffer
		if Execute(context.Background(), []string{"doctor", "--connection", test.path, "--json"}, &out, &diag, strings.NewReader("")) == 0 || out.Len() != 0 {
			t.Fatal("explicit connection silently ignored")
		}
		var result struct{ Error cliError }
		if json.Unmarshal(diag.Bytes(), &result) != nil || result.Error.Code != test.code || result.Error.Hint == "" || strings.Contains(diag.String(), "PRIVATE_") || strings.Contains(diag.String(), test.path) {
			t.Fatalf("unexpected diagnostic for %s", test.code)
		}
	}
}
