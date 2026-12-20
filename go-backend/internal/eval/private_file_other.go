//go:build !unix

package eval

// isMountPoint is not detected outside unix.
func isMountPoint(string) bool { return false }
