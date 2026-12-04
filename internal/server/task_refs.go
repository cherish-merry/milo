package server

import (
	"errors"
	"strings"
)

// messageRefs 是用户在输入框里用 / 引用的技能（可以选多个），写成一段说明附在这条消息后面交给 Agent。
type messageRefs struct {
	Skills []string `json:"skills,omitempty"`
}

const maxMessageRefs = 12

// RefsMarker 开头的这一段是 Milo 附上的引用说明，界面据此把它画成芯片而不是正文。
const RefsMarker = "\n\n〔引用〕"

// resolveMessageRefs 校验引用：技能必须是本机已装的。
func resolveMessageRefs(refs messageRefs) ([]installedSkill, error) {
	if len(refs.Skills) > maxMessageRefs {
		return nil, errors.New("一条消息最多引用 12 个技能")
	}
	var skills []installedSkill
	seen := map[string]bool{}
	for _, id := range refs.Skills {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		found := false
		for _, root := range skillDirectories() {
			if skill, ok := readSkill(root.Source, root.Dir, id, false); ok {
				skills, found = append(skills, skill), true
				break
			}
		}
		if !found {
			return nil, errors.New("引用的技能「" + id + "」没有安装，请重新选择")
		}
	}
	return skills, nil
}

// refsNote 是附在用户消息后的说明。格式固定，界面按 RefsMarker 拆出来显示成芯片。
func refsNote(skills []installedSkill) string {
	if len(skills) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(RefsMarker)
	for _, skill := range skills {
		b.WriteString("\n技能 " + skill.ID + "：按这个技能做（说明在 `" + skill.Path + "`）")
	}
	return b.String()
}
