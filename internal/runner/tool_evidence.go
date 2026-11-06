package runner

import (
	"encoding/json"
	"regexp"
)

var evidenceSecrets = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:sk-(?:ant-)?[\w-]{8,}|gh[pousr]_\w{8,}|github_pat_\w{8,}|AKIA[A-Z0-9]{16})\b`),
	regexp.MustCompile(`(?i)\b(?:Bearer|Basic)\s+[^\s"',;]+`),
	regexp.MustCompile(`(?i)[\w-]*(?:api[_-]?key|token|secret|password|authorization|cookie)[\w-]*["']?\s*[:=]\s*(?:"[^"\n]*"|'[^'\n]*'|[^\s,;&}\n]+)`),
	regexp.MustCompile(`https?://[^/\s:@]+:[^/\s@]+@`),
}

// SafeToolEvidence 保护展示投影，包括已有日志。
func SafeToolEvidence(value string) string {
	for _, pattern := range evidenceSecrets {
		value = pattern.ReplaceAllString(value, "[redacted]")
	}
	return value
}

// 只保留有文档定义的操作字段，绝不包含凭据、环境、提示词或文件正文。
// 保留足够上下文以理解 Read/Glob/Edit 操作。
func toolInputEvidence(raw json.RawMessage) string {
	var input map[string]any
	if json.Unmarshal(raw, &input) != nil {
		return ""
	}
	safe := map[string]any{}
	for _, key := range []string{"file_path", "path", "pattern", "glob", "type", "offset", "limit", "pages", "output_mode", "command", "description", "url", "query"} {
		if value, ok := input[key]; ok {
			safe[key] = value
		}
	}
	if len(safe) == 0 {
		return ""
	}
	value, err := json.MarshalIndent(safe, "", "  ")
	if err != nil {
		return ""
	}
	return truncateToolOutput(SafeToolEvidence(string(value)), 4000)
}
