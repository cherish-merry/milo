package runner

import "testing"

// 新版 Claude Code 会输出 "event" 是字符串的系统事件（如 ui_invalidate），解析时要跳过，不能让整轮失败。
func TestClaudeStreamIgnoresNonObjectEventField(t *testing.T) {
	decoder := newClaudeStreamDecoder(nil)
	decoder.consume([]byte(`{"type":"system","subtype":"ui_invalidate","event":"ui.render","uuid":"u","session_id":"s"}`))
	decoder.consume([]byte(`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}},"session_id":"s"}`))
	if decoder.err != nil {
		t.Fatalf("decode failed: %v", decoder.err)
	}
	if got := decoder.partialText.String(); got != "hi" {
		t.Fatalf("text delta lost after ui event: %q", got)
	}
}
