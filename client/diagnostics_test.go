package client

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestDoctorRejectsUntrustedDetails(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, code string
	}{
		{400, `{"error":{"code":"CLIENT_UNAUTHORIZED","message":"PRIVATE_TOKEN","request_id":"PRIVATE_ID"}}`, "CLIENT_UNAUTHORIZED"},
		{400, `{"error":{"code":"PERMISSION_DENIED","message":"unknown route"}}`, "BROKER_INCOMPATIBLE"},
		{200, `{"revision":"PRIVATE_PATH","status_paging":true}`, "RESPONSE_INCOMPLETE"},
	} {
		c := &Client{token: "test", http: &http.Client{Transport: responseTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})}}
		b, e := c.Diagnose(context.Background())
		contentCode(t, e, tc.code)
		if b.Revision != "" || strings.Contains(e.Error(), "PRIVATE") {
			t.Fatal("reflected remote details")
		}
	}
	contentCode(t, transportError(context.Background(), os.ErrPermission), "BROKER_ACCESS_DENIED")
}
