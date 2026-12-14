package plugin

import (
	"encoding/json"
	"slices"
	"strings"
)

// ReleaseAPIs reads the plugin API versions of the offered bbflow release.
func ReleaseAPIs(apis string) []int {
	var versions []int
	if json.Unmarshal([]byte(apis), &versions) != nil || slices.ContainsFunc(versions, func(v int) bool { return v <= 0 }) {
		return nil
	}
	return versions
}

// Compatibility checks the API of the saved manifests against a bbflow release.
// The update check can also encounter a release without metadata.
func Compatibility(manifests []Manifest, apis string) string {
	if len(manifests) == 0 {
		return ""
	}
	versions := ReleaseAPIs(apis)
	if len(versions) == 0 {
		return "Could not verify plugin compatibility with this bbflow release."
	}
	var names []string
	for _, m := range manifests {
		if !slices.Contains(versions, m.APIVersion) {
			names = append(names, m.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "This bbflow release does not support the installed plugin API for " + strings.Join(names, ", ") + "."
}
