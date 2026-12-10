package runner

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
)

// skills_off.go：按会话关掉一部分技能。角色可以只带它用得上的技能（默认全带），没带的不进这个成员的开场——
// 技能列表是开场里最大的一块（实测 Codex 一个会话约 1.5 万字），成员多数用不上。
// Codex 用 skills.config 逐个关（实测 0.148：关掉的不再出现在技能列表里）；Claude Code 用设置里的 skillOverrides: off（实测同样不再列出）。
// 其他运行时没有对应的开关，照旧全带。

// skillNamePattern 是能安全写进命令行配置的技能名；不符合的名字跳过，不关它。
var skillNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,99}$`)

func cleanSkillNames(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if skillNamePattern.MatchString(name) && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// codexSkillsOffArgs 是放在 Codex 子命令之前的 -c 参数；没有要关的返回空。
func codexSkillsOffArgs(names []string) []string {
	names = cleanSkillNames(names)
	if len(names) == 0 {
		return nil
	}
	entries := make([]string, 0, len(names))
	for _, name := range names {
		entries = append(entries, "{name="+tomlString(name)+",enabled=false}")
	}
	return []string{"-c", "skills.config=[" + strings.Join(entries, ",") + "]"}
}

// claudeSkillsOffArgs 是 Claude Code 的 --settings 参数；没有要关的返回空。
func claudeSkillsOffArgs(names []string) []string {
	names = cleanSkillNames(names)
	if len(names) == 0 {
		return nil
	}
	overrides := map[string]string{}
	for _, name := range names {
		overrides[name] = "off"
	}
	data, err := json.Marshal(map[string]any{"skillOverrides": overrides})
	if err != nil {
		return nil
	}
	return []string{"--settings", string(data)}
}

type skillsOffKey struct{}

// withSkillsOff 把要关的技能带给 Codex 审批通道（它的启动参数在更里层拼）。
func withSkillsOff(ctx context.Context, names []string) context.Context {
	if len(names) == 0 {
		return ctx
	}
	return context.WithValue(ctx, skillsOffKey{}, names)
}

func skillsOffFrom(ctx context.Context) []string {
	names, _ := ctx.Value(skillsOffKey{}).([]string)
	return names
}
