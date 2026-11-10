package runner

import (
	"strings"

	"github.com/milo-dev/milo/internal/prompt"
)

// ResolveLocale 接受应用支持的区域设置，绝不把任意请求头文本当成提示词指令。
// 空值表示调用方未提供区域设置。
func ResolveLocale(value string) string {
	for _, part := range strings.Split(value, ",") {
		language := strings.ToLower(strings.TrimSpace(strings.SplitN(part, ";", 2)[0]))
		if language == "zh" || strings.HasPrefix(language, "zh-") {
			return "zh-CN"
		}
		if language == "en" || strings.HasPrefix(language, "en-") {
			return "en"
		}
	}
	return ""
}

func LocaleGuidance(store *prompt.PromptStore, locale string) string {
	switch ResolveLocale(locale) {
	case "zh-CN":
		return "\n" + prompt.Text(store, "agent_language", "language", "Simplified Chinese (zh-CN)")
	case "en":
		return "\n" + prompt.Text(store, "agent_language", "language", "English (en)")
	default:
		return ""
	}
}
