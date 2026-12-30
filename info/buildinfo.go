// Package info exposes Go build metadata and constructs the HTTP User-Agent
// string used by zsync clients and tools.
package info

import (
	"fmt"
	"runtime/debug"
	"strings"
	"time"
)

// Build metadata populated automatically during package initialization from
// runtime/debug.ReadBuildInfo.
var (
	// VCSRevision is the version control commit hash recorded in build settings.
	VCSRevision string
	// VCSTime is the commit timestamp parsed from the vcs.time build setting.
	VCSTime time.Time
	// MainVersion is the main module version reported by the Go toolchain.
	MainVersion string
	// GoVersion is the Go compiler version used to build the binary.
	GoVersion string
	// BuildInfo is the full formatted build information string.
	BuildInfo string
	// Version combines MainVersion, VCSRevision, VCSTime, and GoVersion into a
	// single human-readable summary string.
	Version string
	// UserAgent is the cached HTTP User-Agent header value built by GetUserAgent.
	UserAgent string
)

// GetUserAgent builds the HTTP User-Agent string from the populated module
// version, VCS revision/timestamp, and Go version. It returns "zsync" if no
// build metadata fields are available.
func GetUserAgent() string {
	var parts []string
	if MainVersion != "" && MainVersion != "(devel)" {
		parts = append(parts, MainVersion)
	}
	if VCSRevision != "" {
		parts = append(parts, VCSRevision)
	}
	if !VCSTime.IsZero() {
		parts = append(parts, VCSTime.Format(time.RFC3339))
	}
	if GoVersion != "" {
		parts = append(parts, GoVersion)
	}
	if len(parts) == 0 {
		return "zsync"
	}
	return fmt.Sprintf("zsync/%s", strings.Join(parts, " "))
}

func init() {
	UserAgent = GetUserAgent()
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	BuildInfo = info.String()
	MainVersion = info.Main.Version
	GoVersion = info.GoVersion
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			VCSRevision = setting.Value
		case "vcs.time":
			VCSTime, _ = time.Parse(time.RFC3339, setting.Value)
		}
	}
	Version = fmt.Sprintf("%s %s (%s) %s", MainVersion, VCSRevision, VCSTime.Format(time.RFC3339), GoVersion)
	UserAgent = GetUserAgent()
}
