package streamproxy

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Usage 是模型请求的 token 用量，沿用 Anthropic 的计法：InputTokens 不含缓存读取和缓存写入的部分。
type Usage struct {
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheReadTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
}

func (u *Usage) Add(other Usage) {
	u.InputTokens += other.InputTokens
	u.OutputTokens += other.OutputTokens
	u.CacheReadTokens += other.CacheReadTokens
	u.CacheCreationTokens += other.CacheCreationTokens
}

// UsageMeter 从转发的响应里读出 token 用量：SSE 取 message_start 的输入和 message_delta 的累计输出，
// 普通 JSON 响应取顶层 usage。只做旁路观察，解析失败不影响转发。
type UsageMeter struct {
	stream  bool
	pending []byte
	body    bytes.Buffer
	usage   Usage
}

const maxMeteredJSON = 4 << 20

func NewUsageMeter(contentType string) *UsageMeter {
	return &UsageMeter{stream: strings.HasPrefix(contentType, "text/event-stream")}
}

// Write 接收转发的每块字节，可以直接作为 Stream 的 observe。
func (m *UsageMeter) Write(data []byte) {
	if !m.stream {
		if m.body.Len()+len(data) <= maxMeteredJSON {
			m.body.Write(data)
		}
		return
	}
	m.pending = append(m.pending, data...)
	for {
		index := bytes.IndexByte(m.pending, '\n')
		if index < 0 {
			if len(m.pending) > 1<<20 {
				m.pending = m.pending[:0]
			}
			return
		}
		line := bytes.TrimSpace(m.pending[:index])
		m.pending = m.pending[index+1:]
		if payload, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			m.event(bytes.TrimSpace(payload))
		}
	}
}

func (m *UsageMeter) event(payload []byte) {
	var event struct {
		Type    string `json:"type"`
		Message struct {
			Usage Usage `json:"usage"`
		} `json:"message"`
		Usage *Usage `json:"usage"`
	}
	if json.Unmarshal(payload, &event) != nil {
		return
	}
	switch event.Type {
	case "message_start":
		m.usage = event.Message.Usage
	case "message_delta":
		if event.Usage != nil {
			// message_delta 的 output_tokens 是累计值。
			m.usage.OutputTokens = event.Usage.OutputTokens
			if event.Usage.InputTokens > 0 {
				m.usage.InputTokens = event.Usage.InputTokens
			}
		}
	}
}

// Result 返回这次响应的用量；中途断开的流式响应返回已经收到的部分。
func (m *UsageMeter) Result() Usage {
	if !m.stream {
		var response struct {
			Usage Usage `json:"usage"`
		}
		if json.Unmarshal(m.body.Bytes(), &response) == nil {
			m.usage = response.Usage
		}
	}
	return m.usage
}
