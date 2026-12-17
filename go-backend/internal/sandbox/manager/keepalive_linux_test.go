package manager

import (
	"net"
	"syscall"
	"testing"
	"time"
)

// Go's default keep-alive gives up after 150 s, later than maxRequest.
func TestDeadRunnerIsNoticedSoon(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	h := newHandler(NewPool(newFakeKube(), PoolConfig{}), testToken, time.Minute)
	conn, err := h.transport.DialContext(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	raw, err := conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	get := func(level, opt int) (v int) {
		if cerr := raw.Control(func(fd uintptr) { v, err = syscall.GetsockoptInt(int(fd), level, opt) }); cerr != nil || err != nil {
			t.Fatal(cerr, err)
		}
		return v
	}
	on := get(syscall.SOL_SOCKET, syscall.SO_KEEPALIVE)
	idle := get(syscall.IPPROTO_TCP, syscall.TCP_KEEPIDLE)
	interval := get(syscall.IPPROTO_TCP, syscall.TCP_KEEPINTVL)
	count := get(syscall.IPPROTO_TCP, syscall.TCP_KEEPCNT)
	// While data is unacknowledged, Linux sends no probes. Then this limit counts.
	if ms := get(syscall.IPPROTO_TCP, tcpUserTimeout); ms == 0 || ms > 30_000 {
		t.Errorf("unacknowledged data is given up after %d ms, want at most 30000", ms)
	}
	if after := idle + interval*count; on == 0 || after > 30 {
		t.Errorf("keep-alive on = %d, a dead runner is noticed after %d s, want at most 30", on, after)
	}
}
