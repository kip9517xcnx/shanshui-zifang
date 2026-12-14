package browserpolicy

import "testing"

func TestValidateValues(t *testing.T) {
	valid := []string{"example.com", "https://example.com/path", "10.0.0.1", "  ", "localhost"}
	if err := ValidateValues(valid); err != nil {
		t.Fatalf("valid values rejected: %v", err)
	}
	invalid := []string{"*", "*.example.com", "bad/path", "no-dot", "http://"}
	for _, value := range invalid {
		if err := ValidateValues([]string{value}); err == nil {
			t.Errorf("ValidateValues(%q) = nil, want an error", value)
		}
	}
}
