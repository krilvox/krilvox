package geoip

import "testing"

func TestCountry(t *testing.T) {
	cases := map[string]string{
		"8.8.8.8":              "us",
		"1.1.1.1":              "au",
		"138.124.231.90":       "de",
		"127.0.0.1":            "",
		"not-an-ip":            "",
		"2001:4860:4860::8888": "",
	}
	for ip, want := range cases {
		if got := Country(ip); got != want {
			t.Errorf("Country(%q) = %q, want %q", ip, got, want)
		}
	}
}
