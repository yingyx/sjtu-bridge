package sdkstdio

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/yingyx/sjtu-bridge/contracts"
)

type fake struct{ calls int }

func (*fake) Capabilities(context.Context) ([]contracts.Capability, error) {
	return []contracts.Capability{}, nil
}
func (f *fake) Invoke(_ context.Context, q contracts.Invocation) (json.RawMessage, error) {
	f.calls++
	return q.Input, nil
}

func TestFramesDoNotReplayOrDispatchMalformedInput(t *testing.T) {
	const valid = `{"v":1,"id":1,"method":"invoke","params":{"capability":"public.calendars.list","input":{"title":"中文"}}}`
	for _, tc := range []struct {
		input string
		calls int
	}{
		{valid + "\n" + valid + "\n", 1},
		{valid, 0},
		{strings.Replace(valid, `"id":1`, `"id":1,"ID":1`, 1) + "\n", 0},
		{strings.Replace(valid, `"title":"中文"`, `"k":1,"K":2`, 1) + "\n", 0},
		{strings.Replace(valid, `"invoke"`, `"owner.grant"`, 1) + "\n", 0},
		{strings.Repeat("x", contracts.MaxJSONBytes+1) + "\n", 0},
	} {
		f := &fake{}
		var output bytes.Buffer
		if err := run(context.Background(), strings.NewReader(tc.input), &output, f, "public"); err != nil {
			t.Fatal(err)
		}
		if f.calls != tc.calls || !strings.Contains(output.String(), `"code":"INVALID_ARGUMENT"`) {
			t.Fatal("unsafe dispatch or missing error", f.calls)
		}
		if tc.calls == 1 && !strings.Contains(output.String(), "中文") {
			t.Fatal("lost UTF-8")
		}
	}
}
