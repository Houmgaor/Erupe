package buildinfo

import "runtime/debug"

// Version is the Erupe release version. Release builds set it from the git tag
// with -ldflags "-X erupe-ce/common/buildinfo.Version=<tag>"; the default is
// bumped by each release-prep commit so source builds stay close.
var Version = "9.8.0"

// Commit returns the short git revision the binary was built from, or
// "unknown" when the build carries no VCS information.
func Commit() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && len(setting.Value) >= 7 {
				return setting.Value[:7]
			}
		}
	}
	return "unknown"
}
