package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
)

func TestMailboxMutationsDiscoverableWithCredentialRequirements(t *testing.T) {
	for _, id := range contracts.MailWriteIDs() {
		t.Run(id, func(t *testing.T) {
			var out, diag bytes.Buffer
			if Execute(context.Background(), []string{"capabilities", "describe", id, "--json"}, &out, &diag, strings.NewReader("")) != 0 {
				t.Fatal(diag.String())
			}
			var usage capabilityUsage
			if json.Unmarshal(out.Bytes(), &usage) != nil || usage.Authorized || !usage.AuthorizationRequired || len(usage.Credentials) != 1 || usage.Credentials[0] != "JAAuthCookie" || !strings.Contains(usage.Example, "--connection CONNECTION_FILE") {
				t.Fatal("missing mutation setup requirements", out.String())
			}
			if usage.CLIFlags["resource_ref"] != "--resource" {
				t.Fatal("mutation schema not bound to CLI")
			}
		})
	}
}
func TestMailboxMutationCLIValidatesBeforeConnection(t *testing.T) {
	for _, tc := range []struct{ id, raw string }{
		{contracts.MailFlagsCapability, `{"account_ref":"sjtumail:account:synthetic-account-01","resource_ref":"mail:folder:2","view":"mail_changed_v1","limit":1,"message_id":"7","expected_modseq":"19","state":"read"}`},
		{contracts.MailMoveCapability, `{"account_ref":"sjtumail:account:synthetic-account-01","resource_ref":"mail:move:2:16","view":"mail_changed_v1","limit":1,"message_id":"7","expected_modseq":"19"}`},
		{contracts.MailDraftCreateCapability, `{"account_ref":"sjtumail:account:synthetic-account-01","resource_ref":"mail:folder:6","view":"mail_changed_v1","limit":1,"subject":"Synthetic","body":""}`},
	} {
		t.Run(tc.id, func(t *testing.T) {
			var out, diag bytes.Buffer
			root := New(&out, &diag, strings.NewReader(tc.raw))
			root.SetArgs(append(contracts.CLIPath(tc.id), "--connection", "synthetic-unused-path", "--input-json-stdin"))
			var typed *contracts.Error
			if e := root.ExecuteContext(context.Background()); !errors.As(e, &typed) || typed.Code != "CONNECTION_PATH_INVALID" {
				t.Fatal("valid input did not reach connection check", e)
			}
			root = New(&out, &diag, strings.NewReader(strings.TrimSuffix(tc.raw, "}")+`,"recipients":["synthetic@example.invalid"]}`))
			root.SetArgs(append(contracts.CLIPath(tc.id), "--connection", "synthetic-unused-path", "--input-json-stdin"))
			var issue *cliError
			if e := root.ExecuteContext(context.Background()); !errors.As(e, &issue) || issue.Code != "INVALID_ARGUMENT" {
				t.Fatal("unreviewed mail field accepted", e)
			}
		})
	}
}

func TestDraftReplacementHasNoDiscoveryOrCLIEntry(t *testing.T) {
	var out, diag bytes.Buffer
	if Execute(context.Background(), []string{"capabilities", "describe", contracts.MailDraftUpdateCapability, "--json"}, &out, &diag, strings.NewReader("")) == 0 {
		t.Fatal("disabled draft replacement was discoverable")
	}
	root := New(&out, &diag, strings.NewReader(""))
	cmd, _, e := root.Find(contracts.CLIPath(contracts.MailDraftUpdateCapability))
	if e == nil && cmd != nil && cmd.Name() == "update" {
		t.Fatal("disabled draft replacement command remains registered")
	}
}
