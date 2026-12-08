package live

import (
	"encoding/json"
	"errors"
	"sync"
)

// Map is the api's copy of every bus's latest state (docs/02 §1), fed by NOTIFY sf_live. After a start or a lost
// LISTEN connection it has missed notices, so each school is warmed from vehicle_live once, by its first live
// request, inside that request's own tenant transaction (RLS): the api never reads another school's rows.
//
// Order: a notice replaces the entry when its fix is at least as new (an on/offline notice carries the last fix's
// time); a warm row only when strictly newer, since anything heard live is at least as fresh as vehicle_live
// (written every 30 s). Safe for concurrent use; the zero value is not — use NewMap. A nil *Map is empty.
type Map struct {
	mu    sync.RWMutex
	buses map[key]Notice
	warm  map[int64]struct{}
	gen   uint64 // bumped by Reset: a warm load started before it doesn't mark the school warm
}

type key struct{ tenant, vehicle int64 }

// NewMap returns an empty map.
func NewMap() *Map { return &Map{buses: map[key]Notice{}, warm: map[int64]struct{}{}} }

// ErrBadNotice is a payload that isn't a Notice for a bus.
var ErrBadNotice = errors.New("live: bad notice")

// Decode parses a NOTIFY payload.
func Decode(payload string) (Notice, error) {
	var n Notice
	if err := json.Unmarshal([]byte(payload), &n); err != nil {
		return Notice{}, errors.Join(ErrBadNotice, err)
	}
	if n.TenantID <= 0 || n.VehicleID <= 0 {
		return Notice{}, ErrBadNotice
	}
	return n, nil
}

// Apply records a notice.
func (m *Map) Apply(n Notice) {
	k := key{n.TenantID, n.VehicleID}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.buses[k]; ok && cur.At > n.At {
		return
	}
	m.buses[k] = n
}

// Reset forgets which schools were warmed (the LISTEN connection was (re)established: notices may have been
// missed). Entries stay; the next warm load merges over them.
func (m *Map) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.warm)
	m.gen++
}

// Warmed reports whether tenant was loaded since the last Reset, and the generation to pass to Warm.
func (m *Map) Warmed(tenant int64) (bool, uint64) {
	if m == nil {
		return true, 0 // nothing to warm into
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.warm[tenant]
	return ok, m.gen
}

// Warm merges tenant's vehicle_live rows (read with gen from Warmed) and marks the school warm unless a Reset
// happened meanwhile. Rows of another tenant are ignored.
func (m *Map) Warm(tenant int64, gen uint64, rows []Notice) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range rows {
		if n.TenantID != tenant {
			continue
		}
		k := key{n.TenantID, n.VehicleID}
		if cur, ok := m.buses[k]; ok && cur.At >= n.At {
			continue
		}
		m.buses[k] = n
	}
	if gen == m.gen {
		m.warm[tenant] = struct{}{}
	}
}

// Get returns a bus's latest state.
func (m *Map) Get(tenant, vehicle int64) (Notice, bool) {
	if m == nil {
		return Notice{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.buses[key{tenant, vehicle}]
	return n, ok
}
