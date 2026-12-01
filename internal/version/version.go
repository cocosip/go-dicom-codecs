// Package version reports the go-dicom-codecs module version recorded in the
// build.
package version

import (
	"runtime/debug"
	"strings"
)

// ModulePath is the module whose version is reported.
const ModulePath = "github.com/cocosip/go-dicom-codecs"

// devel is reported when the build carries no module version.
const devel = "devel"

// buildVersion is injected by the release pipeline, for example
// `-ldflags "-X github.com/cocosip/go-dicom-codecs/internal/version.buildVersion=v1.2.3"`.
var buildVersion string

// buildInfoVersion is read once per process; the Go toolchain embeds the
// module version in the build info when the module is a dependency.
var buildInfoVersion = readModuleVersion()

// Module returns the module version recorded by the Go toolchain, for example
// "v1.0.1", or "devel" for a build from a working tree. A version injected at
// build time with -X takes precedence.
func Module() string {
	if version := normalize(buildVersion); version != devel {
		return version
	}
	return buildInfoVersion
}

// Comment returns the default COM marker text, including the module version.
func Comment() string {
	return "go-dicom-codecs " + Module()
}

func readModuleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return devel
	}
	if info.Main.Path == ModulePath {
		return normalize(info.Main.Version)
	}
	for _, dep := range info.Deps {
		if dep.Path == ModulePath {
			return normalize(dep.Version)
		}
	}
	return devel
}

func normalize(version string) string {
	version = strings.TrimSpace(version)
	if version == "" || version == "(devel)" {
		return devel
	}
	return version
}
