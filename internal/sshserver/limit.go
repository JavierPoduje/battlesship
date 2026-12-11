package sshserver

import (
	"net"
	"sync"
)

// connLimiter caps concurrent TCP connections per remote IP and in total. It
// runs before the SSH handshake, so a flood of half-open connections costs
// almost nothing.
type connLimiter struct {
	mu       sync.Mutex
	perIP    map[string]int
	total    int
	maxPerIP int
	maxTotal int
}

func newConnLimiter(maxPerIP, maxTotal int) *connLimiter {
	return &connLimiter{perIP: map[string]int{}, maxPerIP: maxPerIP, maxTotal: maxTotal}
}

// acquire reserves a slot for ip and reports whether the connection may proceed.
func (l *connLimiter) acquire(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total >= l.maxTotal || l.perIP[ip] >= l.maxPerIP {
		return false
	}
	l.perIP[ip]++
	l.total++
	return true
}

func (l *connLimiter) release(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.perIP[ip]--
	if l.perIP[ip] <= 0 {
		delete(l.perIP, ip)
	}
	l.total--
}

// counts returns the number of open connections (for metrics and tests).
func (l *connLimiter) counts() (total, ips int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.total, len(l.perIP)
}

// wrap returns conn wrapped so that closing it releases its slot exactly once,
// or nil when the limit is reached (the SSH server then closes conn).
func (l *connLimiter) wrap(conn net.Conn) net.Conn {
	ip := remoteIP(conn.RemoteAddr())
	if !l.acquire(ip) {
		return nil
	}
	return &limitedConn{Conn: conn, release: func() { l.release(ip) }}
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

func remoteIP(addr net.Addr) string {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return tcp.IP.String()
	}
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		return addr.String()
	}
	return host
}
