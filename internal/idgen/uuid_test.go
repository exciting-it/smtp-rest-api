package idgen

import (
	"regexp"
	"testing"
)

var uuidV4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewV4Format(t *testing.T) {
	id, err := NewV4()
	if err != nil {
		t.Fatalf("NewV4() error = %v", err)
	}
	if !uuidV4Pattern.MatchString(id) {
		t.Errorf("NewV4() = %q, does not match UUIDv4 pattern", id)
	}
}

func TestNewV4Unique(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		id, err := NewV4()
		if err != nil {
			t.Fatalf("NewV4() error = %v", err)
		}
		if seen[id] {
			t.Fatalf("NewV4() produced duplicate: %s", id)
		}
		seen[id] = true
	}
}
