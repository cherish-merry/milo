package runner

import "strings"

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

func LocaleGuidance(locale string) string {
	switch ResolveLocale(locale) {
	case "zh-CN":
		return "\nResolved application language: Simplified Chinese (zh-CN). Use it unless the user explicitly requests another response language."
	case "en":
		return "\nResolved application language: English (en). Use it unless the user explicitly requests another response language."
	default:
		return ""
	}
}
