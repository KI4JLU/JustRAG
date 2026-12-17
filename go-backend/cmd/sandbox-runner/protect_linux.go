package main

import "syscall"

// protectProcess keeps processes of the same user from tracing this one and
// from reading its memory and environment.
func protectProcess() error {
	if _, _, errno := syscall.RawSyscall(syscall.SYS_PRCTL, syscall.PR_SET_DUMPABLE, 0, 0); errno != 0 {
		return errno
	}
	return nil
}
