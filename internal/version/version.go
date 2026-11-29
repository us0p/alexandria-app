// Package version holds the app's release version. The release build
// stamps it with the linker:
//
//	go build -ldflags "-X github.com/us0p/alexandria-app/internal/version.Version=v1.2.3"
//
// `make build` and `make package` do this from VERSION (by default
// `git describe`), so `alexandria --version` names the build.
package version

import "strings"

// Version is the release tag, or "dev" for an unstamped build.
var Version = "dev"

// String is what `alexandria --version` prints.
func String() string {
	v := strings.TrimSpace(Version)
	if v == "" {
		v = "dev"
	}
	return "alexandria " + v
}
