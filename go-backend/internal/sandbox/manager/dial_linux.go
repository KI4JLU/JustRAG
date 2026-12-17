package manager

import "syscall"

// tcpUserTimeout is TCP_USER_TIMEOUT, which package syscall lacks.
const tcpUserTimeout = 0x12

// limitUnacked gives up a connection whose peer leaves data unacknowledged for
// lostAfter. Linux sends no keep-alive probes in that state.
func limitUnacked(_, _ string, c syscall.RawConn) error {
	var err error
	if cerr := c.Control(func(fd uintptr) {
		err = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, tcpUserTimeout, int(lostAfter.Milliseconds()))
	}); cerr != nil {
		return cerr
	}
	return err
}
