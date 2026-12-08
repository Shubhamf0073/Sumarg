package ingest

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// Config defaults (docs/13 §6). Report policy and camera settings are Sumarg-wide for Phase 1; school settings come
// from tenant_settings.
const (
	configTZ       = "Asia/Kolkata" // business dates are IST (docs/schema.sql header); no per-school zone yet
	tapDedupeS     = 5
	tapJpegQ       = 12
	tapFrame       = "VGA"
	maxConfigRoute = 16 // config.routes maxItems
	maxRouteStops  = 64 // config.routes[].geo maxItems
)

var defaultReport = json.RawMessage(
	`{"movingS":10,"movingM":150,"headingDeg":30,"idleS":120,"offS":1800,"batch":6,"maxBatchS":60}`)

// cardUIDRE is config.roster.cards[][0]: the uid lengths a TAP may carry (4/7/10 bytes).
var cardUIDRE = regexp.MustCompile(`^([0-9A-F]{8}|[0-9A-F]{14}|[0-9A-F]{20})$`)

// errRosterTooBig: the bus carries more cards than a unit holds. The unit keeps its previous config (no child is cut
// from the roster silently); the publisher logs it for the school to split the routes.
var errRosterTooBig = errors.New("ingest: roster over protocol.MaxRosterCards")

// UnitConfigInput is what one unit's config is built from (ConfigStore.Load).
type UnitConfigInput struct {
	UnitID     int64
	UID        string
	TenantID   int64
	TenantCode string
	VehicleID  *int64 // nil = allocated, not installed: no routes, roster or trip
	Status     string
	CfgVer     int32  // stored cfgVer of CfgHash
	CfgHash    []byte // nil = never built
	SpeedKmh   int
	PhotoOnTap bool
	RosterVer  int64
	Routes     []ConfigRouteInput
	Cards      []RosterCard // full names; ordered
	Trip       *protocol.ConfigTrip
}

// ConfigRouteInput is one active route of the unit's bus with its active stops in order.
type ConfigRouteInput struct {
	ID    int64
	Code  string
	Dir   string
	Start string // HH:MM
	Trip  int64  // routes[].trip: the route's trip the unit may start itself; 0 = none
	Stops [][3]float64
}

// RosterCard is a current card of a rider of the bus.
type RosterCard struct {
	UID  string
	Name string // full name as the school entered it
}

// builtConfig is a unit's config without its cfgVer, and the hash that decides whether cfgVer moves.
type builtConfig struct {
	cfg  protocol.Config
	hash []byte
	// skipped counts data left out because the protocol can't carry it (routes beyond 16, stops beyond 64, cards
	// with a uid the unit can't read); logged, never fatal.
	skipped int
}

// buildConfig turns one unit's data into its config.v1 (cfgVer 0: set by the publisher once the hash is compared).
func buildConfig(in UnitConfigInput) (builtConfig, error) {
	speed := in.SpeedKmh
	photo := in.PhotoOnTap
	dedupe, minRide, jpegQ := tapDedupeS, MinRideS, tapJpegQ
	cfg := protocol.Config{V: 1, TK: in.TenantCode, Report: defaultReport,
		School: &protocol.ConfigSchool{TZ: configTZ, SpeedKmh: &speed},
		Tap: &protocol.ConfigTap{DedupeS: &dedupe, MinRideS: &minRide, Photo: &photo, JpegQ: &jpegQ,
			Frame: tapFrame}}
	b := builtConfig{}
	if in.VehicleID != nil {
		for _, r := range in.Routes {
			if len(cfg.Routes) == maxConfigRoute {
				b.skipped++
				continue
			}
			if r.ID > math.MaxInt32 { // the unit holds ids as int32 and would refuse the whole config (docs/13 §6)
				b.skipped++
				continue
			}
			if r.Trip > math.MaxInt32 {
				b.skipped++
				r.Trip = 0
			}
			geo := r.Stops
			if len(geo) > maxRouteStops {
				b.skipped += len(geo) - maxRouteStops
				geo = geo[:maxRouteStops]
			}
			cfg.Routes = append(cfg.Routes, protocol.ConfigRoute{ID: r.ID, Code: r.Code, Dir: r.Dir, Start: r.Start,
				Trip: r.Trip, Geo: geo})
		}
		roster := &protocol.ConfigRoster{Ver: in.RosterVer, Cards: [][2]string{}}
		seen := map[string]bool{}
		for _, c := range in.Cards {
			if !cardUIDRE.MatchString(c.UID) || seen[c.UID] {
				b.skipped++
				continue
			}
			seen[c.UID] = true
			roster.Cards = append(roster.Cards, [2]string{c.UID, firstName(c.Name)})
		}
		if len(roster.Cards) > protocol.MaxRosterCards {
			return builtConfig{}, fmt.Errorf("%w: %d cards", errRosterTooBig, len(roster.Cards))
		}
		cfg.Roster = roster
		cfg.Trip = in.Trip
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		return builtConfig{}, fmt.Errorf("ingest: config: %w", err)
	}
	h := sha256.Sum256(body)
	b.cfg, b.hash = cfg, h[:]
	return b, nil
}

// encodeConfig sets cfgVer and checks the document against config.v1 before it may be published.
func encodeConfig(cfg protocol.Config, ver int32) ([]byte, error) {
	cfg.CfgVer = int(ver)
	body, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("ingest: config: %w", err)
	}
	if err := protocol.Validate("config", body); err != nil {
		return nil, fmt.Errorf("ingest: config invalid at %q", protocol.Where(err))
	}
	return body, nil
}

// firstName is what a unit may show of a child (docs/07 §3): the first word of the name, at most
// protocol.MaxRosterNameLen characters. Never empty (the schema needs 1–15).
func firstName(full string) string {
	f := strings.Fields(full)
	if len(f) == 0 {
		return "-"
	}
	n := f[0]
	if utf8.RuneCountInString(n) > protocol.MaxRosterNameLen {
		r := []rune(n)
		n = string(r[:protocol.MaxRosterNameLen])
	}
	return n
}
