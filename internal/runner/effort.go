package runner

import "regexp"

// effortPattern 是思考强度档位的形状：CLI 用小写英文单词表示（low、medium、high、xhigh、max、ultra 等）。
var effortPattern = regexp.MustCompile(`^[a-z]{1,16}$`)

// ValidEffort 判断是否为可交给 CLI 的思考强度；空值表示沿用 CLI 自己的设置。
func ValidEffort(effort string) bool { return effort == "" || effortPattern.MatchString(effort) }
