package team

import (
	"strings"
	"testing"
)

func TestNormalizeRoleAvatarImage(t *testing.T) {
	ok := Role{Name: "设计", Binding: Binding{Runtime: "claude-code"}, Avatar: Avatar{Image: "data:image/jpeg;base64,/9j/4AAQSkZJRg=="}}
	if err := NormalizeRole(&ok); err != nil {
		t.Fatalf("valid image rejected: %v", err)
	}
	for _, image := range []string{"https://example.com/a.png", "data:image/svg+xml;base64,PHN2Zz4=", "data:image/png;base64," + strings.Repeat("A", MaxAvatarImageBytes)} {
		bad := Role{Name: "设计", Binding: Binding{Runtime: "claude-code"}, Avatar: Avatar{Image: image}}
		if err := NormalizeRole(&bad); err == nil {
			t.Fatalf("image %.40q should be rejected", image)
		}
	}
}
