package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// downlinkEvery is how often ingest rebuilds every unit's config from the database and sends queued commands (M3.5).
// The api runs in another container, so a portal change reaches a unit within this (polling can't miss a change).
const downlinkEvery = 10 * time.Second

// DownlinkStore is the database side of the downlink (DBDownlink in production).
type DownlinkStore interface {
	// LoadConfigs returns every allocated/installed unit with the data its config is built from.
	// now picks each route's trip of the IST day (routes[].trip).
	LoadConfigs(ctx context.Context, now time.Time) ([]UnitConfigInput, error)
	// SetConfigVersion stores hash as the unit's config and returns its cfgVer: the next one when the hash changed,
	// else the stored one.
	SetConfigVersion(ctx context.Context, in UnitConfigInput, hash []byte) (int32, error)
	// ExpireCommands expires open commands whose exp has passed.
	ExpireCommands(ctx context.Context, now time.Time) (int64, error)
	// QueuedCommands lists the queued commands (command.v1 without id) of these units, oldest first.
	QueuedCommands(ctx context.Context, unitIDs []int64) ([]QueuedCommand, error)
	MarkCommandSent(ctx context.Context, id int64, at time.Time) error
}

// QueuedCommand is a unit_commands row waiting to be sent.
type QueuedCommand struct {
	ID     int64
	UnitID int64
	Cmd    []byte // command.v1 without id
}

// downConn is one open unit connection as the downlink sees it.
type downConn struct {
	ref    any // the broker's handle for drop
	unit   Unit
	config []string // the unit's own config topics this connection subscribes to (any {tk})
	cmd    []string // its cmd topics
}

// downNet is the broker as the downlink uses it (mochiNet; a fake in tests).
type downNet interface {
	conns() []downConn
	// publish sends a QoS 1 message to the topic's subscribers; retain also stores it (an empty retained payload
	// deletes the topic's retained message).
	publish(topic string, payload []byte, retain bool) error
	// retain stores a retained message without sending it (the subscribe in progress delivers it once).
	retain(topic string, payload []byte)
	drop(ref any)
}

// downlink publishes each unit's retained config.v1 (docs/13 §6) and sends queued unit_commands.
//
// The config goes on the config topic(s) the unit subscribed to, whatever {tk} it used ("_pool" before it learnt its
// school): retained messages are matched by exact topic, and {tk} is never trusted for anything else (invariant 1).
// Each unit's retained topics are tracked here; topics it no longer subscribes to are cleared, so a unit's config
// (children's first names) is kept on as few topics as possible and only ever readable by that unit (ACL).
//
// The broker keeps retained messages in memory: after a restart, the first tick and every subscribe publish again,
// with the cfgVer stored in bus_units (same data, same cfgVer).
type downlink struct {
	store DownlinkStore
	net   downNet
	clock clock.Clock
	log   *slog.Logger

	tickMu sync.Mutex // one tick at a time (Run's ticker; tests call tick too)

	mu       sync.Mutex
	units    map[int64]*downUnit // by bus_units.id, allocated/installed units only
	expected map[int64]Unit      // what bus_units says now; a connection that differs is dropped
}

type downUnit struct {
	payload  []byte
	hash     []byte
	retained map[string]bool // topics holding payload as their retained message
	lastErr  string          // last build error logged (logged again only when it changes)
}

func newDownlink(store DownlinkStore, net downNet, clk clock.Clock, log *slog.Logger) *downlink {
	return &downlink{store: store, net: net, clock: clk, log: log, units: map[int64]*downUnit{},
		expected: map[int64]Unit{}}
}

// subscribed is called when a unit's connection subscribes to one of its config topics: the current config is set as
// that topic's retained message so the subscribe delivers it. Before the first tick there is nothing yet: the tick
// publishes it. session is every config topic that connection now subscribes to (topic included, ≤ maxSubsPerChannel):
// the unit's other retained topics are cleared at once, so reconnecting with new {tk} values between ticks can't
// pile up retained copies (an offline unit keeps its retained topics until the next connect).
func (d *downlink) subscribed(unitID int64, topic string, session []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	du := d.units[unitID]
	if du == nil || du.payload == nil {
		return
	}
	for t := range du.retained {
		if t != topic && !slices.Contains(session, t) {
			d.net.retain(t, nil) // an empty retained message deletes the topic's (no publish from inside the hook)
			delete(du.retained, t)
		}
	}
	if du.retained[topic] {
		return
	}
	d.net.retain(topic, du.payload)
	du.retained[topic] = true
}

// tick is one downlink round: drop connections whose allocation changed, rebuild and publish configs, expire and
// send commands.
func (d *downlink) tick(ctx context.Context) {
	d.tickMu.Lock()
	defer d.tickMu.Unlock()
	ins, err := d.store.LoadConfigs(ctx, d.clock.Now())
	if err != nil {
		d.log.Error("ingest: load unit configs", slog.Any("error", err))
		return
	}
	d.mu.Lock()
	d.expected = make(map[int64]Unit, len(ins))
	for _, in := range ins {
		d.expected[in.UnitID] = Unit{ID: in.UnitID, UID: in.UID, TenantID: in.TenantID, VehicleID: in.VehicleID,
			Status: in.Status}
	}
	d.mu.Unlock()
	byUnit := map[int64][]downConn{}
	for _, c := range d.dropMoved(d.net.conns()) {
		byUnit[c.unit.ID] = append(byUnit[c.unit.ID], c)
	}

	present := map[int64]bool{}
	for _, in := range ins {
		present[in.UnitID] = true
		d.publishUnit(ctx, in, byUnit[in.UnitID])
	}
	d.forgetGone(present)
	d.sendCommands(ctx, byUnit)
}

// dropMoved closes connections whose unit was reallocated (other school or bus, installed, stock, repair, retired)
// since it connected: its snapshot from CONNECT would put its data in the wrong place. It reconnects with the new one,
// or is refused if it is no longer allocated.
// It returns the connections kept.
func (d *downlink) dropMoved(conns []downConn) []downConn {
	d.mu.Lock()
	defer d.mu.Unlock()
	kept := conns[:0]
	for _, c := range conns {
		want, ok := d.expected[c.unit.ID]
		if ok && want.TenantID == c.unit.TenantID && sameTrip(want.VehicleID, c.unit.VehicleID) &&
			want.Status == c.unit.Status {
			kept = append(kept, c)
			continue
		}
		d.log.Info("unit reallocated while connected: disconnecting", slog.String("uid", c.unit.UID),
			slog.Int64("unit_id", c.unit.ID))
		d.net.drop(c.ref)
	}
	return kept
}

// publishUnit builds the unit's config and puts it on its topics when it changed or a topic lacks it.
func (d *downlink) publishUnit(ctx context.Context, in UnitConfigInput, conns []downConn) {
	d.mu.Lock()
	du := d.units[in.UnitID]
	if du == nil {
		du = &downUnit{retained: map[string]bool{}}
		d.units[in.UnitID] = du
	}
	d.mu.Unlock()

	payload, hash, err := d.build(ctx, in, du)
	if err != nil {
		if msg := err.Error(); msg != du.lastErr {
			du.lastErr = msg
			d.log.Error("ingest: unit config not published; the unit keeps its previous one",
				slog.String("uid", in.UID), slog.Int64("tenant_id", in.TenantID), slog.Any("error", err))
		}
		return
	}
	du.lastErr = ""

	d.mu.Lock()
	defer d.mu.Unlock()
	changed := !bytes.Equal(du.hash, hash)
	du.payload, du.hash = payload, hash
	targets := map[string]bool{}
	for _, c := range conns {
		for _, t := range c.config {
			targets[t] = true
		}
	}
	if len(targets) == 0 { // not connected (or not subscribed yet): keep the topics it had, updated
		for t := range du.retained {
			targets[t] = true
		}
	}
	for t := range du.retained {
		if !targets[t] {
			d.clear(t)
			delete(du.retained, t)
		}
	}
	for t := range targets {
		if du.retained[t] && !changed {
			continue
		}
		if err := d.net.publish(t, payload, true); err != nil {
			d.log.Error("ingest: publish unit config", slog.String("uid", in.UID), slog.Any("error", err))
			delete(du.retained, t)
			continue
		}
		du.retained[t] = true
	}
}

// build returns the unit's encoded config and its hash, taking the next cfgVer when the hash changed.
func (d *downlink) build(ctx context.Context, in UnitConfigInput, du *downUnit) ([]byte, []byte, error) {
	b, err := buildConfig(in)
	if err != nil {
		return nil, nil, err
	}
	if b.skipped > 0 && du.hash == nil {
		d.log.Warn("ingest: unit config leaves out data the protocol can't carry (routes > 16, stops > 64, bad uids)",
			slog.String("uid", in.UID), slog.Int("skipped", b.skipped))
	}
	if bytes.Equal(du.hash, b.hash) && du.payload != nil {
		return du.payload, du.hash, nil
	}
	ver := in.CfgVer
	if !bytes.Equal(in.CfgHash, b.hash) || ver < 1 {
		if ver, err = d.store.SetConfigVersion(ctx, in, b.hash); err != nil {
			return nil, nil, fmt.Errorf("store cfgVer: %w", err)
		}
	}
	payload, err := encodeConfig(b.cfg, ver)
	if err != nil {
		return nil, nil, err
	}
	return payload, b.hash, nil
}

// forgetGone clears the retained configs of units that are no longer allocated or installed.
func (d *downlink) forgetGone(present map[int64]bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, du := range d.units {
		if present[id] {
			continue
		}
		for t := range du.retained {
			d.clear(t)
		}
		delete(d.units, id)
	}
}

func (d *downlink) clear(topic string) {
	if err := d.net.publish(topic, nil, true); err != nil {
		d.log.Error("ingest: clear retained config", slog.Any("error", err))
	}
}

// sendCommands expires old commands and sends the queued ones of units that are connected and subscribed to cmd.
// A command is marked sent after the broker took it: a failure in between sends it again (the unit acks by id).
func (d *downlink) sendCommands(ctx context.Context, byUnit map[int64][]downConn) {
	now := d.clock.Now()
	if _, err := d.store.ExpireCommands(ctx, now); err != nil {
		d.log.Error("ingest: expire unit commands", slog.Any("error", err))
	}
	topics := map[int64][]string{}
	ids := []int64{}
	d.mu.Lock()
	for id, cs := range byUnit {
		if _, ok := d.expected[id]; !ok {
			continue
		}
		for _, c := range cs {
			topics[id] = append(topics[id], c.cmd...)
		}
		if len(topics[id]) > 0 {
			ids = append(ids, id)
		}
	}
	d.mu.Unlock()
	if len(ids) == 0 {
		return
	}
	cmds, err := d.store.QueuedCommands(ctx, ids)
	if err != nil {
		d.log.Error("ingest: queued unit commands", slog.Any("error", err))
		return
	}
	for _, c := range cmds {
		payload, err := withCommandID(c.Cmd, c.ID)
		if err != nil {
			d.log.Error("ingest: unit command unreadable", slog.Int64("command_id", c.ID), slog.Any("error", err))
			continue
		}
		sent := false
		for _, t := range topics[c.UnitID] {
			if err := d.net.publish(t, payload, false); err != nil {
				d.log.Error("ingest: publish unit command", slog.Int64("command_id", c.ID), slog.Any("error", err))
				continue
			}
			sent = true
		}
		if !sent {
			continue
		}
		if err := d.store.MarkCommandSent(ctx, c.ID, now); err != nil {
			d.log.Error("ingest: mark unit command sent", slog.Int64("command_id", c.ID), slog.Any("error", err))
		}
	}
}

// commandIDPrefix: command.v1 id of unit_commands row n is "c<n>"; the unit echoes it in its ack.
const commandIDPrefix = "c"

func withCommandID(cmd []byte, id int64) ([]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(cmd, &m); err != nil {
		return nil, fmt.Errorf("command json: %w", err)
	}
	m["id"] = json.RawMessage(strconv.Quote(commandIDPrefix + strconv.FormatInt(id, 10)))
	b, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("command json: %w", err)
	}
	return b, nil
}

// errNotOurCommand: an ack id that is not "c<n>" (no command of ours).
var errNotOurCommand = errors.New("ingest: ack for no unit_commands row")

// commandID parses an ack id back to the unit_commands id.
func commandID(s string) (int64, error) {
	if len(s) < 2 || s[:1] != commandIDPrefix || s[1] == '0' || len(s) > 20 {
		return 0, errNotOurCommand
	}
	n, err := strconv.ParseInt(s[1:], 10, 64)
	if err != nil || n <= 0 {
		return 0, errNotOurCommand
	}
	return n, nil
}
