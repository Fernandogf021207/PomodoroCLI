package version

// Version is the current release of pomo.
// Set via -ldflags "-X github.com/wakeupfern/pomo/internal/version.Version=x.y.z" at build time.
var Version = "dev"

// Commit is the short git SHA injected at build time.
var Commit = "unknown"
