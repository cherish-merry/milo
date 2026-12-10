package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNodeEvidenceLines(t *testing.T) {
	raw := json.RawMessage(`{"delivered":"成片","checked":"桌面和手机各看了一遍","evidence":[
		{"kind":"command","ref":"node verify.cjs","summary":"桌面和手机各看了一遍"},
		{"kind":"screenshot","ref":"/tmp/v/desktop.png","summary":"验收时的截图"},
		{"kind":"file","ref":"/w/a.md","summary":""},
		{"kind":"link","ref":"https://example.com","summary":"线上页"},
		{"kind":"screenshot","ref":"/tmp/v/phone.png","summary":"验收时的截图"}]}`)
	lines := nodeEvidenceLines(raw)
	text := strings.Join(lines, "\n")
	want := []string{"试了：桌面和手机各看了一遍", "命令 node verify.cjs", "截图 /tmp/v/desktop.png：验收时的截图", "文件 /w/a.md", "链接 https://example.com：线上页", "（还有 1 条证据）"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %q", lines)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("line %d = %q, want %q\n%s", i, lines[i], want[i], text)
		}
	}
	if got := nodeEvidenceLines(json.RawMessage(`{"delivered":"x"}`)); len(got) != 0 {
		t.Fatalf("no evidence, no lines: %q", got)
	}
	if got := nodeEvidenceLines(nil); got != nil {
		t.Fatalf("nil result: %q", got)
	}
}
