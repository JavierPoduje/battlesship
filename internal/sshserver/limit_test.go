package sshserver

import (
	"net"
	"sync"
	"testing"
)

type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }

type fakeConn struct {
	net.Conn
	addr net.Addr
}

func (c fakeConn) RemoteAddr() net.Addr { return c.addr }
func (c fakeConn) Close() error         { return nil }

func conn(ip string) net.Conn { return fakeConn{addr: fakeAddr(ip + ":5000")} }

func TestPerIPLimit(t *testing.T) {
	l := newConnLimiter(2, 100)
	a := l.wrap(conn("1.1.1.1"))
	b := l.wrap(conn("1.1.1.1"))
	if a == nil || b == nil {
		t.Fatal("first two connections must be accepted")
	}
	if l.wrap(conn("1.1.1.1")) != nil {
		t.Fatal("third connection from the same IP must be refused")
	}
	if l.wrap(conn("2.2.2.2")) == nil {
		t.Fatal("another IP must still be accepted")
	}
	_ = a.Close()
	_ = a.Close() // double close must release only once
	if total, _ := l.counts(); total != 2 {
		t.Fatalf("total = %d after one close, want 2", total)
	}
	if l.wrap(conn("1.1.1.1")) == nil {
		t.Fatal("a slot freed by Close must be reusable")
	}
}

func TestGlobalLimit(t *testing.T) {
	l := newConnLimiter(10, 3)
	for i, ip := range []string{"1.0.0.1", "1.0.0.2", "1.0.0.3"} {
		if l.wrap(conn(ip)) == nil {
			t.Fatalf("connection %d refused under the global cap", i)
		}
	}
	if l.wrap(conn("1.0.0.4")) != nil {
		t.Fatal("connection over the global cap must be refused")
	}
}

func TestLimiterIsConcurrencySafe(t *testing.T) {
	l := newConnLimiter(1000, 1000)
	var wg sync.WaitGroup
	for range 500 {
		wg.Go(func() {
			if c := l.wrap(conn("9.9.9.9")); c != nil {
				_ = c.Close()
			}
		})
	}
	wg.Wait()
	if total, ips := l.counts(); total != 0 || ips != 0 {
		t.Fatalf("leaked slots: total=%d ips=%d", total, ips)
	}
}
