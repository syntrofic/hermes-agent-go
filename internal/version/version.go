// Package version holds build identity. Values are overridden with -ldflags.
package version

var (
	// Version is the upstream Hermes Agent release this build targets for parity.
	Version = "0.23.6"
	// ReleaseDate is upstream's __release_date__ for that release.
	ReleaseDate = "2026.9.24"
	// Channel mirrors upstream's release channel label.
	Channel = "stable"
	// UpstreamCommit is the upstream commit the parity baseline was cut from.
	UpstreamCommit = "a6d60eda2aa6d0bf59189a79647ca8e35600a141"
	// Commit is this repository's build commit (set by ldflags).
	Commit = "dev"
)

// Line is the first line of `hermes --version`.
func Line() string {
	return "Hermes Agent v" + Version + " (" + ReleaseDate + ") · " + Channel + " · local " + UpstreamCommit[:12]
}
