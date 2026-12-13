package publicsource

import (
	"net/http"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
	"github.com/yingyx/sjtu-bridge/internal/transport"
)

func TestCursorBindsQueryAndBounds(t *testing.T) {
	in := contracts.ListInput{Limit: 10, Query: "测试"}
	c, e := Start(in, "test", "测试", 100)
	if e != nil {
		t.Fatal(e)
	}
	c.Digest = strings.Repeat("a", 64)
	c.Page = 2
	in.Cursor = c.String()
	if _, e = Start(in, "test", "测试", 100); e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"other"} {
		if _, e = Start(in, id, "测试", 100); e == nil {
			t.Fatal("foreign capability cursor accepted")
		}
	}
	if _, e = Start(in, "test", "other", 100); e == nil {
		t.Fatal("foreign query cursor accepted")
	}
	c.Page = 101
	in.Cursor = c.String()
	if _, e = Start(in, "test", "测试", 100); e == nil {
		t.Fatal("over-budget page accepted")
	}
}
func TestResponseChecksAndPlainText(t *testing.T) {
	r := transport.Reply{Status: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: []byte(`{}`)}
	if e := Check(r, "application/json", 10); e != nil {
		t.Fatal(e)
	}
	r.Status = 302
	if e := Check(r, "application/json", 10); e == nil {
		t.Fatal("redirect accepted")
	}
	r.Status = 200
	r.Header.Set("Content-Type", "text/html")
	if e := Check(r, "application/json", 10); e == nil {
		t.Fatal("wrong media accepted")
	}
	if got := Plain(`<p>测试<span>文字</span></p><script>untrusted()</script><iframe>hidden</iframe><p>第二段</p>`); got != "测试文字\n第二段" {
		t.Fatal(got)
	}
}
