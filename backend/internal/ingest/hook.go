package ingest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/ratelimit"
)

// Unit is a connected unit as bus_units knows it. The tenant and bus come from this row, never from the topic
// (invariant 1).
type Unit struct {
	ID        int64
	UID       string
	TenantID  int64
	VehicleID *int64 // nil while allocated but not installed
	Status    string // allocated | installed
}

// UnitRecord is bus_units' row for a uid, as the auth hook reads it.
type UnitRecord struct {
	ID         int64
	UID        string
	SecretHash string
	TenantID   *int64
	VehicleID  *int64
	Status     string
}

// ErrUnknownUnit is what a UnitStore returns for a uid that is not in bus_units.
var ErrUnknownUnit = errors.New("ingest: unknown unit")

// UnitStore looks a unit up by uid (platform pool, read-only).
type UnitStore interface {
	UnitForAuth(ctx context.Context, uid string) (UnitRecord, error)
}

// Message is one publish from an authenticated unit on one of its own topics.
type Message struct {
	Unit     Unit
	Channel  string // ChanTelemetry, ChanStatus, ChanAck, ChanPhoto
	PhotoSeq uint64 // the TAP event's seq, for ChanPhoto
	Payload  []byte
	Retain   bool // as the unit sent it; the broker itself never stores a unit's message (see OnPublish)
	Received time.Time
}

// Sink takes a unit's publish before the broker acknowledges it. An error withholds the PUBACK, so the unit keeps the
// message in its journal and sends it again (invariant 5). Handle must be idempotent: a unit resends anything it did
// not see acknowledged. nil = accept everything (tests); main uses the Pipeline.
type Sink interface {
	Handle(ctx context.Context, m Message) error
}

// Presence is implemented by a Sink that records units going offline. The broker calls Offline from OnDisconnect when
// the unit has no other open connection (a take-over keeps it online), and not while the broker itself shuts down.
type Presence interface {
	Offline(ctx context.Context, u Unit, at time.Time) error
}

// OfflineSweeper is implemented by a Sink that keeps the buses' online flag. The broker calls SweepOffline every
// minute, from offlineGrace after it started (units reconnect after a restart), with the units connected now.
type OfflineSweeper interface {
	SweepOffline(ctx context.Context, connected []int64) error
}

const (
	secretLen          = 32 // devicesecret.Generate: 24 random bytes, base64url
	minKeepalive       = 10 // seconds; firmware uses 120 (docs/13 §1). 0 would turn the read deadline off.
	maxKeepalive       = 900
	defaultAuthTimeout = 5 * time.Second // DB lookup + waiting for an argon2 slot
	sinkTimeout        = 10 * time.Second
	argon2Concurrency  = 2 // .claude/rules/backend.md: Argon2 behind a semaphore of 2
)

// hook is the broker's only mochi hook: CONNECT authentication, the ACL, and publish limits.
type hook struct {
	mqtt.HookBase
	units   UnitStore
	verify  func(plain, encoded string) (bool, error)
	sink    Sink
	clock   clock.Clock
	log     *slog.Logger
	stats   *stats
	argon2  chan struct{}      // semaphore
	backoff *ratelimit.Backoff // failed connects per uid + client address
	perUnit *ratelimit.Limiter // publishes per unit
	base    context.Context    // the broker's Run context; set before the listeners start
	// authTimeout bounds the lookup and the wait for an argon2 slot (defaultAuthTimeout; tests shorten it).
	authTimeout time.Duration

	mu    sync.RWMutex
	conns map[*mqtt.Client]Unit // authenticated connections; looked up by the ACL and publish hooks

	down   *downlink         // nil = no config publisher (Deps.Downlink unset)
	topics *mqtt.TopicsIndex // the broker's subscription index (OnSubscribe evicts superseded filters)
}

func (h *hook) ID() string { return "sumarg-units" }

func (h *hook) Provides(b byte) bool {
	return bytes.Contains([]byte{mqtt.OnConnectAuthenticate, mqtt.OnACLCheck, mqtt.OnPublish, mqtt.OnWill,
		mqtt.OnDisconnect, mqtt.OnSubscribe, mqtt.OnSubscribed}, []byte{b})
}

// OnConnectAuthenticate: cheap checks first, then bus_units, and argon2 only for a known unit that may connect.
// The order matters: unknown uids and malformed CONNECTs never reach argon2 (docs/07 §4), and at most two argon2
// checks run at once.
func (h *hook) OnConnectAuthenticate(cl *mqtt.Client, pk packets.Packet) bool {
	uid := string(pk.Connect.Username)
	if !h.wellFormed(cl, pk, uid) {
		h.stats.malformed.Add(1)
		return false
	}
	key := uid + "|" + ratelimit.IPKey(clientAddr(cl))
	if !h.backoff.Claim(key) {
		h.stats.throttled.Add(1)
		return false
	}
	ctx, cancel := context.WithTimeout(h.base, h.authTimeout)
	defer cancel()
	rec, err := h.units.UnitForAuth(ctx, uid)
	switch {
	case errors.Is(err, ErrUnknownUnit):
		h.stats.unknown.Add(1)
		return false
	case err != nil:
		h.backoff.Refund(key) // our failure, not the unit's
		h.stats.errors.Add(1)
		h.log.Error("mqtt connect: unit lookup failed", slog.String("uid", uid), slog.Any("error", err))
		return false
	}
	if (rec.Status != "installed" && rec.Status != "allocated") || rec.TenantID == nil {
		h.stats.refused.Add(1) // stock, repair, retired (a stolen unit): docs/07 §4
		return false
	}
	select {
	case h.argon2 <- struct{}{}:
	case <-ctx.Done():
		h.backoff.Refund(key) // a reconnect storm after a restart must not back real units off
		h.stats.busy.Add(1)
		return false
	}
	ok, err := h.verify(string(pk.Connect.Password), rec.SecretHash)
	<-h.argon2
	if err != nil {
		h.stats.errors.Add(1)
		h.log.Error("mqtt connect: stored secret hash is unusable", slog.String("uid", uid), slog.Any("error", err))
		return false
	}
	if !ok {
		h.stats.badSecret.Add(1)
		return false
	}
	h.backoff.Succeeded(key)
	u := Unit{ID: rec.ID, UID: rec.UID, TenantID: *rec.TenantID, VehicleID: rec.VehicleID, Status: rec.Status}
	h.mu.Lock()
	h.conns[cl] = u
	h.mu.Unlock()
	h.log.Info("unit connected", slog.String("uid", u.UID), slog.Int64("unit_id", u.ID),
		slog.Int64("tenant_id", u.TenantID), slog.String("status", u.Status))
	return true
}

// wellFormed: MQTT 3.1.1, client id = username = a bus_units uid, a 32-character secret, a keep-alive that keeps the
// read deadline on, and a Last Will (if any) on the unit's own status topic. mochi does not check the Will topic
// against the ACL when it sends it, so it is checked here.
func (h *hook) wellFormed(cl *mqtt.Client, pk packets.Packet, uid string) bool {
	if pk.ProtocolVersion != 4 || !pk.Connect.UsernameFlag || !pk.Connect.PasswordFlag || cl.ID != uid ||
		!uidRE.MatchString(uid) || len(pk.Connect.Password) != secretLen ||
		pk.Connect.Keepalive < minKeepalive || pk.Connect.Keepalive > maxKeepalive {
		return false
	}
	if pk.Connect.WillFlag {
		ch, _, ok := ownTopic(pk.Connect.WillTopic, uid)
		if !ok || ch != ChanStatus || pk.Connect.WillQos > 1 {
			return false
		}
	}
	return true
}

// unit is the authenticated unit behind a connection.
func (h *hook) unit(cl *mqtt.Client) (Unit, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	u, ok := h.conns[cl]
	return u, ok
}

// OnACLCheck: publish only to the unit's own telemetry/status/ack/photo topics, subscribe only to its own
// config/cmd. Anything else, including any wildcard filter, is refused.
func (h *hook) OnACLCheck(cl *mqtt.Client, topic string, write bool) bool {
	u, ok := h.unit(cl)
	if !ok {
		return false
	}
	ch, _, ok := ownTopic(topic, u.UID)
	if !ok {
		h.stats.aclDenied.Add(1)
		return false
	}
	if write {
		ok = mayPublish(ch)
	} else {
		ok = maySubscribe(ch) && withinSubscribeCap(cl, u.UID, ch, topic)
	}
	if !ok {
		h.stats.aclDenied.Add(1)
	}
	return ok
}

// poolTK is the {tk} of a unit not yet allocated to a school (docs/13 §2).
const poolTK = "_pool"

// maxSubsPerChannel caps the config (and cmd) topics one session holds. {tk} is free-form and the config is retained
// on every config topic a unit subscribes to, so without a cap a unit could grow the broker's retained store without
// bound by varying {tk}. Two covers the real case: "_pool" and the school's code (docs/13 §2). OnSubscribe keeps it
// there by replacing; this is the backstop for one SUBSCRIBE naming several new {tk}.
const maxSubsPerChannel = 2

// withinSubscribeCap: the session may add topic unless it already holds maxSubsPerChannel other filters of the same
// channel. mochi adds each filter of a SUBSCRIBE right after its ACL check, so one packet can't pass the cap either.
func withinSubscribeCap(cl *mqtt.Client, uid, channel, topic string) bool {
	n := 0
	for f := range cl.State.Subscriptions.GetAll() {
		if f == topic {
			return true // resubscribe
		}
		if ch, _, ok := ownTopic(f, uid); ok && ch == channel {
			n++
		}
	}
	return n < maxSubsPerChannel
}

// OnSubscribe runs before the ACL. A unit subscribing to its config or cmd topic under a school {tk} has taken that
// code (a new school after a reallocation, docs/13 §2): the session's filters of the same channel under any other
// school {tk} are dropped, so it holds "_pool" and one school's topics at most. Sessions persist (clean session
// false), so without this a reallocated unit would keep its previous school's topics. Nothing is refused here.
func (h *hook) OnSubscribe(cl *mqtt.Client, pk packets.Packet) packets.Packet {
	if cl.Net.Inline || h.topics == nil {
		return pk
	}
	u, ok := h.unit(cl)
	if !ok {
		return pk
	}
	for _, sub := range pk.Filters {
		ch, _, ok := ownTopic(sub.Filter, u.UID)
		if !ok || !maySubscribe(ch) || topicTK(sub.Filter) == poolTK {
			continue
		}
		for f := range cl.State.Subscriptions.GetAll() {
			if f == sub.Filter || topicTK(f) == poolTK {
				continue
			}
			if fch, _, ok := ownTopic(f, u.UID); ok && fch == ch {
				h.topics.Unsubscribe(f, cl.ID)
				cl.State.Subscriptions.Delete(f)
			}
		}
	}
	return pk
}

// topicTK is the {tk} segment of a v1 topic ("" if it has none).
func topicTK(topic string) string {
	p := strings.SplitN(topic, "/", 4)
	if len(p) < 4 {
		return ""
	}
	return p[2]
}

// OnPublish runs after the ACL and before the PUBACK: the per-unit rate limit, then the sink. A rejected packet gets
// no PUBACK, so a QoS 1 message stays in the unit's journal.
//
// Nothing a unit sends is retained by the broker. Retained messages are kept per topic and {tk} is free-form, so a
// unit could otherwise grow the retained store without bound by varying it; and nobody would read them: units can't
// subscribe to status, and the server takes status from the sink. Only the server's own config is retained (M3.5).
func (h *hook) OnPublish(cl *mqtt.Client, pk packets.Packet) (packets.Packet, error) {
	if cl.Net.Inline {
		return pk, nil // the server's own publishes (config/cmd, downlink.go)
	}
	u, ok := h.unit(cl)
	if !ok {
		return pk, packets.ErrRejectPacket
	}
	if !h.perUnit.Allow(u.UID) {
		h.stats.unitLimited.Add(1)
		return pk, packets.ErrRejectPacket
	}
	ch, seq, _ := ownTopic(pk.TopicName, u.UID) // the ACL has already accepted the topic
	retain := pk.FixedHeader.Retain
	pk.FixedHeader.Retain = false
	if h.sink != nil {
		ctx, cancel := context.WithTimeout(h.base, sinkTimeout)
		defer cancel()
		err := h.sink.Handle(ctx, Message{Unit: u, Channel: ch, PhotoSeq: seq, Payload: pk.Payload,
			Retain: retain, Received: h.clock.Now()})
		if err != nil {
			h.stats.sinkFailed.Add(1)
			h.log.Warn("mqtt publish not stored", slog.String("uid", u.UID), slog.String("channel", ch),
				slog.Any("error", err))
			return pk, packets.ErrRejectPacket
		}
	}
	return pk, nil
}

// OnSubscribed: a unit subscribing to one of its config topics gets its current config as that topic's retained
// message (docs/13 §6), whatever {tk} it used. The ACL has already refused any other topic.
func (h *hook) OnSubscribed(cl *mqtt.Client, pk packets.Packet, codes []byte) {
	if h.down == nil || cl.Net.Inline {
		return
	}
	u, ok := h.unit(cl)
	if !ok {
		return
	}
	for i, sub := range pk.Filters {
		if i >= len(codes) || codes[i] > packets.CodeGrantedQos2.Code {
			continue
		}
		if ch, _, ok := ownTopic(sub.Filter, u.UID); ok && ch == ChanConfig {
			h.down.subscribed(u.ID, sub.Filter, configFilters(cl, u.UID))
		}
	}
}

// configFilters are the unit's own config topics the session subscribes to.
func configFilters(cl *mqtt.Client, uid string) []string {
	var out []string
	for f := range cl.State.Subscriptions.GetAll() {
		if ch, _, ok := ownTopic(f, uid); ok && ch == ChanConfig {
			out = append(out, f)
		}
	}
	return out
}

// OnWill: the Last Will (checked at CONNECT to be the unit's own status) is delivered but not retained, for the same
// reason as OnPublish. It does not pass through OnPublish or the Sink: the offline status comes from OnDisconnect.
func (h *hook) OnWill(_ *mqtt.Client, w mqtt.Will) (mqtt.Will, error) {
	w.Retain = false
	return w, nil
}

// OnDisconnect forgets the connection and, when it was the unit's last one, tells the Sink the unit is offline. A
// newer connection of the same unit (session take-over) is a different *mqtt.Client, so it keeps its entry and the
// unit stays online. During shutdown (base cancelled) nothing is recorded: the units reconnect to the next ingest.
func (h *hook) OnDisconnect(cl *mqtt.Client, _ error, _ bool) {
	at := h.clock.Now()
	h.mu.Lock()
	u, ok := h.conns[cl]
	delete(h.conns, cl)
	if ok {
		for _, other := range h.conns {
			if other.ID == u.ID {
				ok = false
				break
			}
		}
	}
	h.mu.Unlock()
	p, presence := h.sink.(Presence)
	if !ok || !presence || h.base == nil || h.base.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(h.base, sinkTimeout)
	defer cancel()
	if err := p.Offline(ctx, u, at); err != nil {
		h.stats.sinkFailed.Add(1)
		h.log.Warn("mqtt unit offline not stored", slog.String("uid", u.UID), slog.Any("error", err))
	}
}

// connected is the number of authenticated connections still open.
func (h *hook) connected() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for cl := range h.conns {
		if !cl.Closed() {
			n++
		}
	}
	return n
}

// connectedUnits is the ids of the units with an open authenticated connection.
func (h *hook) connectedUnits() []int64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	ids := make([]int64, 0, len(h.conns))
	seen := make(map[int64]struct{}, len(h.conns))
	for cl, u := range h.conns {
		if _, dup := seen[u.ID]; dup || cl.Closed() {
			continue
		}
		seen[u.ID] = struct{}{}
		ids = append(ids, u.ID)
	}
	return ids
}

// sweep forgets closed connections that OnDisconnect never saw: mochi returns without calling it when the CONNACK or
// the session's resend fails after authentication succeeded (common on a flaky 4G link).
func (h *hook) sweep() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for cl := range h.conns {
		if cl.Closed() {
			delete(h.conns, cl)
		}
	}
}

func clientAddr(cl *mqtt.Client) *netip.Addr {
	host, _, err := net.SplitHostPort(cl.Net.Remote)
	if err != nil {
		return nil
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return nil
	}
	return &a
}
