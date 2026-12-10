// Package version holds the build version, injected at link time.
package version

// Version is overridden with -ldflags "-X github.com/mailsail/mailsail/internal/version.Version=...".
var Version = "dev"
