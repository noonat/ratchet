//go:build linux || darwin

package proc

// HasExited lets a test wait for a child that Run has not waited for yet.
var HasExited = hasExited
