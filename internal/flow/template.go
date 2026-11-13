package flow

import (
	"strings"
)

// Normalized 把仍按分字段写入的环节说明合成一篇文档，把结构化依赖写进使用说明的“## 依赖”小节。
// 只用于读取与保存；MiloHub 包摘要按原始内容计算，不经过这里。
func (s FlowSpec) Normalized() FlowSpec {
	return s.withStepDocuments().withDependencyNotes()
}

// 依赖是写在使用说明里的声明，不和技能强绑定：早期的结构化依赖读取时转成“## 依赖”小节，结构化字段清空。
func (s FlowSpec) withDependencyNotes() FlowSpec {
	if len(s.Dependencies.Skills) == 0 && len(s.Dependencies.CLIs) == 0 {
		return s
	}
	titles := map[string]string{}
	for _, step := range s.Steps {
		titles[step.ID] = step.Title
	}
	line := func(kind, name, minVersion, reason string, requiredBy []string) string {
		text := "- " + kind + "：`" + name + "`"
		if minVersion != "" {
			text += "（" + minVersion + " 及以上）"
		}
		var used []string
		for _, id := range requiredBy {
			if title := titles[id]; title != "" {
				used = append(used, title)
			}
		}
		if len(used) > 0 {
			text += "，用于" + strings.Join(used, "、")
		}
		if reason = strings.TrimSpace(reason); reason != "" {
			text += "。" + reason
		}
		return text
	}
	var lines []string
	for _, skill := range s.Dependencies.Skills {
		lines = append(lines, line("技能", skill.ID, skill.MinVersion, skill.Reason, skill.RequiredBy))
	}
	for _, cli := range s.Dependencies.CLIs {
		lines = append(lines, line("命令行工具", cli.Command, cli.MinVersion, cli.Reason, cli.RequiredBy))
	}
	readme := strings.TrimSpace(s.Readme)
	if readme != "" {
		readme += "\n\n"
	}
	s.Readme = readme + "## 依赖\n\n" + strings.Join(lines, "\n")
	s.Dependencies = FlowDependencies{}
	return s
}

// 节点只有一篇 Markdown 文档（存于 Objective）。早期把目标、交付物、完成标准、参考资料分字段存放，
// 读取时按模板小节合成一篇，原字段清空；只有目标的节点保持原文。
func (s FlowSpec) withStepDocuments() FlowSpec {
	merged := false
	for _, step := range s.Steps {
		if strings.TrimSpace(step.DeliverableDescription) != "" || strings.TrimSpace(step.CompletionCriteria) != "" || strings.TrimSpace(step.ReferenceMaterials) != "" {
			merged = true
			break
		}
	}
	if !merged {
		return s
	}
	steps := make([]Step, len(s.Steps))
	for i, step := range s.Steps {
		steps[i] = step
		deliverable, criteria, refs := strings.TrimSpace(step.DeliverableDescription), strings.TrimSpace(step.CompletionCriteria), strings.TrimSpace(step.ReferenceMaterials)
		if deliverable == "" && criteria == "" && refs == "" {
			continue
		}
		sections := []string{"## 目标\n\n" + strings.TrimSpace(step.Objective)}
		for _, part := range [][2]string{{"交付物", deliverable}, {"完成标准", criteria}, {"参考资料", refs}} {
			if part[1] != "" {
				sections = append(sections, "## "+part[0]+"\n\n"+part[1])
			}
		}
		steps[i].Objective = strings.Join(sections, "\n\n")
		steps[i].DeliverableDescription, steps[i].CompletionCriteria, steps[i].ReferenceMaterials = "", "", ""
	}
	s.Steps = steps
	return s
}
