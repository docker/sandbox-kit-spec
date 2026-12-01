package spec

import "fmt"

// CheckKitPlatform reports whether an image config's os and architecture
// name a Kit platform (SPEC-v3 §10.1): linux on any architecture, or
// darwin on arm64, the only architecture macOS is virtualized on.
func CheckKitPlatform(os, architecture string) error {
	if (os == "linux" && architecture != "") || (os == "darwin" && architecture == "arm64") {
		return nil
	}
	return fmt.Errorf("kit image declares platform %q; a kit is linux/<arch> or darwin/arm64", os+"/"+architecture)
}
