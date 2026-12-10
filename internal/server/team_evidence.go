package server

import (
	"encoding/json"
	"strconv"
	"strings"
)

// team_evidence.go：成员交回时，把每一项的证据写进给群主的交代里（以前只写「证据 N 条」）。
// 群主验收先看证据：成员试了什么、跑了哪条命令、截图在哪，对得上就通过，只在有缺口或矛盾时才自己查，
// 省掉它重跑一遍的来回（用户 12-09：借鉴 orca「概括成员的证据，只在有缺口或矛盾时才重跑检查」）。

const memberEvidenceLimit = 4

// nodeEvidenceLines 把一项结果里的「试了什么」和证据整理成几行，最多 memberEvidenceLimit 条证据。
func nodeEvidenceLines(raw json.RawMessage) []string {
	var holder struct {
		Checked  string `json:"checked"`
		Evidence []struct {
			Kind    string `json:"kind"`
			Ref     string `json:"ref"`
			Summary string `json:"summary"`
		} `json:"evidence"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &holder) != nil {
		return nil
	}
	var lines []string
	checked := strings.TrimSpace(holder.Checked)
	if checked != "" {
		lines = append(lines, "试了："+clipRunes(checked, 200))
	}
	labels := map[string]string{"command": "命令", "screenshot": "截图", "file": "文件", "link": "链接"}
	for i, evidence := range holder.Evidence {
		if i == memberEvidenceLimit {
			lines = append(lines, "（还有 "+strconv.Itoa(len(holder.Evidence)-memberEvidenceLimit)+" 条证据）")
			break
		}
		ref := strings.TrimSpace(evidence.Ref)
		if ref == "" {
			continue
		}
		label := labels[evidence.Kind]
		if label == "" {
			label = "证据"
		}
		line := label + " " + clipRunes(ref, 160)
		// 说明和「试了什么」一样时不重复写。
		if summary := strings.TrimSpace(evidence.Summary); summary != "" && summary != checked {
			line += "：" + clipRunes(summary, 80)
		}
		lines = append(lines, line)
	}
	return lines
}
