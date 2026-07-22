package service

import "testing"

func TestNormalizeUnit(t *testing.T) {
	if got := normalizeUnit("nginx"); got != "nginx.service" {
		t.Fatalf("got %q", got)
	}
	if unitPattern.MatchString("../bad.service") {
		t.Fatal("unsafe unit accepted")
	}
}
