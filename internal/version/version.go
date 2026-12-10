// Package version holds the build version, injected at link time.
package version

// Version is overridden with -ldflags "-X github.com/mailsail-app/mailsail/internal/version.Version=...".
var Version = "dev"
