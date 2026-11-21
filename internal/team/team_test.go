package team

import (
	"errors"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	n := 0
	return NewStore(t.TempDir(), func() time.Time { n++; return time.Date(2026, 11, 19, 10, 0, n, 0, time.UTC) }, func() string { n++; return "id" + string(rune('0'+n)) })
}

func TestRolesRoundTrip(t *testing.T) {
	s := newTestStore(t)
	r := &Role{Name: " 代码助手 ", Job: "写代码", Binding: Binding{Runtime: "codex", Model: "gpt-5.1-codex", Effort: "high"}, Avatar: Avatar{Color: "zz"}, Enabled: true}
	if err := s.SaveRole(r); err != nil {
		t.Fatal(err)
	}
	if r.ID == "" || r.Avatar.Glyph != "代" || r.Avatar.Color != "c1" || r.Name != "代码助手" {
		t.Fatalf("normalized role: %+v", r)
	}
	roles, err := s.ListRoles()
	if err != nil || len(roles) != 1 {
		t.Fatalf("list: %v %d", err, len(roles))
	}
	r.Job = "改代码"
	if err := s.SaveRole(r); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.LoadRole(r.ID)
	if err != nil || loaded.Job != "改代码" || loaded.CreatedAt.IsZero() {
		t.Fatalf("load after update: %v %+v", err, loaded)
	}
	if err := s.SaveRole(&Role{Name: "", Binding: Binding{Runtime: "codex"}}); err == nil {
		t.Fatal("empty name should fail")
	}
	if err := s.SaveRole(&Role{Name: "x", Binding: Binding{}}); err == nil {
		t.Fatal("empty runtime should fail")
	}
}

func TestGroupsRequireKnownMembersAndDropDeletedRoles(t *testing.T) {
	s := newTestStore(t)
	coder := &Role{Name: "代码助手", Binding: Binding{Runtime: "codex"}, Enabled: true}
	if err := s.SaveRole(coder); err != nil {
		t.Fatal(err)
	}
	g := &Group{Name: "周会小网页", Owner: Binding{Runtime: "claude-code"}, Members: []string{coder.ID, coder.ID, "ghost"}}
	if err := s.NormalizeGroup(g); err == nil {
		t.Fatal("unknown member should fail")
	}
	g.Members = []string{coder.ID, coder.ID}
	if err := s.NormalizeGroup(g); err != nil || len(g.Members) != 1 {
		t.Fatalf("normalize: %v %v", err, g.Members)
	}
	if err := s.SaveGroup(g); err != nil || g.ID == "" {
		t.Fatalf("save: %v", err)
	}
	if err := s.DeleteRole(coder.ID); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.LoadGroup(g.ID)
	if err != nil || len(loaded.Members) != 0 {
		t.Fatalf("members after role deletion: %v %v", err, loaded)
	}
	if err := s.DeleteGroup(g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.LoadGroup(g.ID); !errors.Is(err, ErrGroupNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}
