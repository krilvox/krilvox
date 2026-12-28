package profiles

import "testing"

func TestNormalizeHostMasks(t *testing.T) {
	masks, bad := NormalizeHostMasks([]string{
		" HTTPS://Example.COM/path?x=1 ", "*.YouTube.com:443", "example.com", "*.example.com", "", "1.2.3.4", "bad host", "-bad.com",
	})
	if len(bad) != 3 {
		t.Fatalf("bad = %v, want 3 invalid", bad)
	}
	want := []string{"example.com", "*.youtube.com", "*.example.com"}
	if len(masks) != len(want) {
		t.Fatalf("masks = %v, want %v", masks, want)
	}
	for i := range want {
		if masks[i] != want[i] {
			t.Fatalf("masks[%d] = %q, want %q", i, masks[i], want[i])
		}
	}
}

func TestHostMaskBaseAndMatch(t *testing.T) {
	if got := HostMaskBase("*.Example.com"); got != "example.com" {
		t.Fatalf("base = %q", got)
	}
	if !MatchHostMask("*.example.com", "api.example.com") || !MatchHostMask("*.example.com", "example.com") {
		t.Fatal("wildcard must match subdomains and the base domain")
	}
	if MatchHostMask("*.example.com", "example.org") || MatchHostMask("example.com", "api.example.com") {
		t.Fatal("unexpected match")
	}
}
