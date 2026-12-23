package pages

import "testing"

func TestViewHome(t *testing.T) {
	if got := ViewHome(); got != "Home" {
		t.Errorf("ViewHome() = %q, want Home", got)
	}
}
