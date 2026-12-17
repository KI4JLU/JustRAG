//go:build !linux

package manager

import "syscall"

func limitUnacked(_, _ string, _ syscall.RawConn) error { return nil }
