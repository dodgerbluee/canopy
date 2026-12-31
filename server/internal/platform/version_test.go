package platform

import "testing"

func TestVersionIsAReleaseNumberOrDev(t *testing.T) {
	for given, want := range map[string]string{
		"1.4.0":      "1.4.0",
		"2.0.0-rc.1": "2.0.0-rc.1",
		"":           "dev",
		"dev":        "dev",
		"latest":     "dev",
		"v1.4.0":     "dev",
		"1.4":        "dev",
		"dev-851891cacc57165f4b5d0a504006816ef5b2f6e1": "dev",
		"1.4.0-851891c": "dev",
	} {
		if got := releaseOrDev(given); got != want {
			t.Errorf("%q shows as %q, want %q", given, got, want)
		}
	}
}
