package registry

import "testing"

func TestCurrentKey(t *testing.T) {
	tests := []struct {
		name   string
		stored string
		want   string
	}{
		{"empty stays empty", "", ""},
		{"current key unchanged", "github.com/acme/widget", "github.com/acme/widget"},
		{"path case kept", "github.com/Acme/Widget", "github.com/Acme/Widget"},
		{"legacy port dropped", "gitlab.example.com:2222/g/p", "gitlab.example.com/g/p"},
		{"legacy scheme and port dropped", "https:gitlab.example.com:8443/g/sub/p", "gitlab.example.com/g/sub/p"},
		{"refused key returned unchanged", "gitlab.example.com/g/p.git", "gitlab.example.com/g/p.git"},
		{"refused charset returned unchanged", "example.org/g/p q", "example.org/g/p q"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CurrentKey(tt.stored); got != tt.want {
				t.Errorf("CurrentKey(%q) = %q, want %q", tt.stored, got, tt.want)
			}
		})
	}
}
