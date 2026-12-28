package updater

import "testing"

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		cur, lat string
		want     bool
	}{
		{"0.3.0", "0.3.0", false},
		{"0.3.0", "v0.3.1", true},
		{"0.3.0", "0.4.0", true},
		{"0.3.10", "0.3.9", false},
		{"0.2.9", "0.3.0", true},
		{"v0.3.0-rc1", "0.3.0", false},
	}
	for _, c := range cases {
		if got := IsNewerVersion(c.cur, c.lat); got != c.want {
			t.Errorf("IsNewerVersion(%q,%q)=%v want %v", c.cur, c.lat, got, c.want)
		}
	}
}

func TestParseLatestAppRelease(t *testing.T) {
	data := []byte(`{"tag_name":"v0.3.1","html_url":"https://github.com/krilvox/krilvox/releases/tag/v0.3.1","assets":[{"name":"Krilvox-0.3.1-win64-setup.exe","browser_download_url":"https://example.com/setup.exe"}]}`)
	rel, err := ParseLatestAppRelease(data)
	if err != nil {
		t.Fatal(err)
	}
	if rel.TagName != "v0.3.1" || rel.SetupDownloadURL() != "https://example.com/setup.exe" {
		t.Fatalf("unexpected release: %+v", rel)
	}
	if _, err := ParseLatestAppRelease([]byte(`{}`)); err == nil {
		t.Fatal("expected error for missing tag")
	}
}
