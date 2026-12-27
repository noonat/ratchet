package cli

import "runtime/debug"

// version returns the module version that Go embeds in the binary (AGC-16).
func version() string {
	return versionOf(debug.ReadBuildInfo())
}

func versionOf(info *debug.BuildInfo, ok bool) string {
	if !ok || info.Main.Version == "" {
		return "(devel)"
	}
	return info.Main.Version
}
