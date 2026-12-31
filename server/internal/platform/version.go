package platform

import "regexp"

// version is set when a release is built:
//
//	-ldflags "-X canopy/server/internal/platform.version=1.4.0"
var version string

var release = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-(alpha|beta|rc)(\.\d+)?)?$`)

// Version is the release number people see, or "dev" for every other build. A
// commit is never shown as if it were a release.
func Version() string { return releaseOrDev(version) }

func releaseOrDev(v string) string {
	if release.MatchString(v) {
		return v
	}
	return "dev"
}
