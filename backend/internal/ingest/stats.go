package ingest

import (
	"log/slog"
	"sync/atomic"
)

// stats counts refused and dropped traffic. A flood of bad connects must not become a flood of log lines, so the
// broker logs one summary per interval (docs/07 S7: unknown units refused and counted).
type stats struct {
	ipLimited   atomic.Int64 // connects over the per-address limit (closed before TLS)
	full        atomic.Int64 // connects over the open-connection cap
	malformed   atomic.Int64 // not 3.1.1, id ≠ username, bad uid/secret shape, keep-alive, Will topic
	throttled   atomic.Int64 // uid + address in failure backoff
	unknown     atomic.Int64 // uid not in bus_units (no argon2)
	refused     atomic.Int64 // stock / repair / retired unit (no argon2)
	busy        atomic.Int64 // no argon2 slot within the auth timeout
	badSecret   atomic.Int64
	errors      atomic.Int64 // database or stored-hash problems
	aclDenied   atomic.Int64
	unitLimited atomic.Int64 // publishes over the per-unit limit (no PUBACK)
	sinkFailed  atomic.Int64
}

// drain returns the non-zero counters as log attributes and resets them.
func (s *stats) drain() []any {
	var out []any
	for _, c := range []struct {
		name string
		v    *atomic.Int64
	}{
		{"ip_limited", &s.ipLimited}, {"full", &s.full}, {"malformed", &s.malformed}, {"throttled", &s.throttled},
		{"unknown_unit", &s.unknown}, {"refused_status", &s.refused}, {"argon2_busy", &s.busy},
		{"bad_secret", &s.badSecret}, {"errors", &s.errors}, {"acl_denied", &s.aclDenied},
		{"unit_rate_limited", &s.unitLimited}, {"sink_failed", &s.sinkFailed},
	} {
		if n := c.v.Swap(0); n != 0 {
			out = append(out, slog.Int64(c.name, n))
		}
	}
	return out
}
