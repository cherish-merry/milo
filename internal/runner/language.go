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

// LocaleName 是写进会话规则的应用语言；界面语言未知时为空，规则里按默认语言处理。
func LocaleName(locale string) string {
	switch ResolveLocale(locale) {
	case "zh-CN":
		return "简体中文（zh-CN）"
	case "en":
		return "英文（en）"
	default:
		return ""
	}
}
