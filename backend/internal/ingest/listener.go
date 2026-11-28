package ingest

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mochi-mqtt/server/v2/listeners"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/ratelimit"
)

// listener is a mochi listener that applies the limits that must hold before anyone has authenticated:
//
//   - connects per client address per minute (ratelimit.Limiter; generous, since many buses can share one
//     carrier-grade NAT address);
//   - a cap on open TCP connections (connected units + room for handshakes), so a flood can't exhaust memory;
//   - a deadline for the TLS handshake and the CONNECT packet (mochi waits forever for the first packet). mochi
//     replaces the deadline with 1.5 × keep-alive once CONNECT is read.
//
// tlsConfig nil = plain TCP (the local simulator port only; config refuses it outside APP_ENV=local).
type listener struct {
	id, addr  string
	tlsConfig *tls.Config
	perIP     *ratelimit.Limiter
	maxOpen   int64
	handshake time.Duration
	stats     *stats
	clock     clock.Clock
	log       *slog.Logger

	mu   sync.Mutex
	ln   net.Listener
	end  atomic.Bool
	open atomic.Int64
}

var _ listeners.Listener = (*listener)(nil)

func (l *listener) ID() string { return l.id }

// Address is the bound address once Init ran (the configured one before), so tests can listen on :0.
func (l *listener) Address() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ln != nil {
		return l.ln.Addr().String()
	}
	return l.addr
}

func (l *listener) Protocol() string {
	if l.tlsConfig != nil {
		return "tls"
	}
	return "tcp"
}

func (l *listener) Init(*slog.Logger) error {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", l.addr)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.ln = ln
	l.mu.Unlock()
	return nil
}

func (l *listener) Serve(establish listeners.EstablishFn) {
	for {
		conn, err := l.ln.Accept()
		if err != nil {
			if l.end.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			// e.g. out of file descriptors: don't spin, don't stop listening for good.
			l.log.Warn("mqtt accept failed", slog.String("listener", l.id), slog.Any("error", err))
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if l.end.Load() {
			_ = conn.Close()
			return
		}
		if !l.perIP.Allow(ratelimit.IPKey(remoteAddr(conn))) {
			l.stats.ipLimited.Add(1)
			_ = conn.Close()
			continue
		}
		if l.open.Add(1) > l.maxOpen {
			l.open.Add(-1)
			l.stats.full.Add(1)
			_ = conn.Close()
			continue
		}
		var c net.Conn = &countedConn{Conn: conn, open: &l.open}
		_ = c.SetDeadline(l.clock.Now().Add(l.handshake))
		if l.tlsConfig != nil {
			c = tls.Server(c, l.tlsConfig) // the handshake runs on the first read, under the deadline
		}
		go func() {
			// mochi closes the connection when this returns. Refused connects are counted by the hook; the error
			// itself (EOF, bad CONNECT, wrong secret) is not worth a log line per attempt.
			if err := establish(l.id, c); err != nil {
				l.log.Debug("mqtt connection ended", slog.String("listener", l.id), slog.Any("error", err))
			}
		}()
	}
}

func (l *listener) Close(closeClients listeners.CloseFn) {
	if l.end.CompareAndSwap(false, true) {
		closeClients(l.id)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ln != nil {
		_ = l.ln.Close()
	}
}

func remoteAddr(c net.Conn) *netip.Addr {
	ap, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		return nil
	}
	a := ap.Addr()
	return &a
}

// countedConn gives its slot back exactly once, however often it is closed.
type countedConn struct {
	net.Conn
	open *atomic.Int64
	once sync.Once
}

func (c *countedConn) Close() error {
	c.once.Do(func() { c.open.Add(-1) })
	return c.Conn.Close()
}
