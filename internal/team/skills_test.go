package team

import (
	"strings"
	"testing"
)

func TestRoleSkillsNormalize(t *testing.T) {
	some := Role{Name: "开发", Binding: Binding{Runtime: "codex"}, SkillsMode: SkillsSome, Skills: []string{" gitepic ", "gitepic", "", "code-review"}, SkillsOff: []string{"modao"}}
	if err := NormalizeRole(&some); err != nil {
		t.Fatal(err)
	}
	if some.SkillsMode != SkillsSome || strings.Join(some.Skills, ",") != "gitepic,code-review" || some.SkillsOff != nil {
		t.Fatalf("picked skills are cleaned and the old list is dropped: %+v", some)
	}
	all := Role{Name: "开发", Binding: Binding{Runtime: "codex"}, SkillsMode: "weird", Skills: []string{"gitepic"}, SkillsOff: []string{"modao", "modao"}}
	if err := NormalizeRole(&all); err != nil {
		t.Fatal(err)
	}
	if all.SkillsMode != "" || all.Skills != nil || strings.Join(all.SkillsOff, ",") != "modao" {
		t.Fatalf("carrying everything keeps only the legacy list: %+v", all)
	}
}
