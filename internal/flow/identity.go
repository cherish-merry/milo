package flow

import (
	"fmt"
	"regexp"
	"strings"
)

var slugSeparator = regexp.MustCompile(`[^a-z0-9._-]+`)

// Slug 把名称或标识压成可做目录名的小写短串；全是中文等非 ASCII 字符时返回空串。
func Slug(value string) string {
	slug := strings.Trim(slugSeparator.ReplaceAllString(strings.ToLower(strings.TrimSpace(value)), "-"), "-._")
	if len(slug) > 48 {
		slug = strings.TrimRight(slug[:48], "-._")
	}
	return slug
}

// UnusedIdentity 避开已占用的标识和名称：目录按名称归并，重名的 Flow 会彼此遮蔽。
func UnusedIdentity(flows []FlowSpec, id, name string) (string, string) {
	ids, names := map[string]bool{}, map[string]bool{}
	for _, flow := range flows {
		ids[flow.ID] = true
		names[strings.TrimSpace(flow.Name)] = true
	}
	name = strings.TrimSpace(name)
	base := Slug(id)
	if base == "" {
		base = Slug(name)
	}
	if base == "" {
		base = "flow"
	}
	nextID, nextName := base, name
	for suffix := 2; ids[nextID]; suffix++ {
		nextID = fmt.Sprintf("%s-%d", base, suffix)
	}
	for suffix := 2; names[nextName]; suffix++ {
		nextName = fmt.Sprintf("%s (%d)", name, suffix)
	}
	return nextID, nextName
}

// ReviseFlow 在最新修订 baseRevision 之上整份写入新内容，作为新修订：标识沿用，来源和
// 仍存在的环节的画布排版保留。最新修订已不是 baseRevision 时返回 ErrFlowRevisionConflict。
func (f *Store) ReviseFlow(spec FlowSpec, baseRevision int) (FlowSpec, error) {
	base, err := f.LoadFlow(spec.ID, baseRevision)
	if err != nil {
		return FlowSpec{}, err
	}
	spec.APIVersion, spec.Source, spec.Revision = APIVersion, base.Source, baseRevision+1
	ids := map[string]bool{}
	for _, step := range spec.Steps {
		ids[step.ID] = true
	}
	spec.Presentation = retainPresentation(base.Presentation, ids)
	if err = f.saveFlow(spec, &baseRevision); err != nil {
		return FlowSpec{}, err
	}
	return spec.Normalized(), nil
}
