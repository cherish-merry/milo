package server

import (
	"os"
	"slices"
	"strings"

	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// team_skills.go：成员按角色带技能（用户 12-09：成员可以按需加载技能，默认全选；不要把全部技能列出来勾，而是按需选择）。
// 角色默认带全部；选了「只带选中的」就只带那几个。只对群里的成员生效，单聊任务和群主照旧全带。
// Claude Code 和 Codex 能把没选的技能从开场里拿掉（见 runner/skills_off.go）；其他运行时没有这个开关，
// 改在成员规则里写一句只用哪几个（见 memberSkillsNote）。

// skillSwitchRuntimes 是能按技能关的运行时。
var skillSwitchRuntimes = map[string]bool{"claude-code": true, "codex": true}

// installedSkillNames 返回这个运行时会加载的技能名（技能说明里的 name），按名字排好。
func installedSkillNames(runtime string) []string {
	seen := map[string]bool{}
	var names []string
	for _, root := range skillDirectories() {
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			skill, ok := readSkill(root.Source, root.Dir, entry.Name(), false)
			if !ok || seen[skill.Name] || !slices.Contains(skillRuntimes(skill.ID), runtime) {
				continue
			}
			seen[skill.Name] = true
			names = append(names, skill.Name)
		}
	}
	slices.Sort(names)
	return names
}

func (s *Service) memberRole(t *task.Task) *team.Role {
	if t == nil || t.Parent == nil || t.Parent.Role == "" {
		return nil
	}
	role, err := s.team().LoadRole(t.Parent.Role)
	if err != nil {
		return nil
	}
	return role
}

// memberSkillsOff 返回成员这一轮要从开场里拿掉的技能名；运行时不支持或角色带全部时为空。
func (s *Service) memberSkillsOff(t *task.Task) []string {
	role := s.memberRole(t)
	if role == nil {
		return nil
	}
	if role.SkillsMode != team.SkillsSome {
		return role.SkillsOff
	}
	runtime := t.EffectiveRuntime()
	if !skillSwitchRuntimes[runtime] {
		return nil
	}
	var off []string
	for _, name := range installedSkillNames(runtime) {
		if !slices.Contains(role.Skills, name) {
			off = append(off, name)
		}
	}
	return off
}

// memberSkillsNote 是给不能隐藏技能的运行时写进成员规则的一句：只用选中的那几个。能隐藏的运行时不需要这句。
func (s *Service) memberSkillsNote(t *task.Task) string {
	role := s.memberRole(t)
	if role == nil || role.SkillsMode != team.SkillsSome || skillSwitchRuntimes[t.EffectiveRuntime()] {
		return ""
	}
	if len(role.Skills) == 0 {
		return "这次不用任何技能，列表里看得到的也不要用。"
	}
	return "技能只用这几个：" + strings.Join(role.Skills, "、") + "。列表里看得到的其他技能不要用。"
}
