package ingest

import (
	"errors"

	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/packets"
)

// errReallocated is the stop cause of a connection dropped because its unit's allocation changed.
var errReallocated = errors.New("ingest: unit reallocated")

// mochiNet is downNet on the embedded broker: the server's inline client publishes; the hook knows the connections.
type mochiNet struct {
	srv  *mqtt.Server
	hook *hook
}

func (m mochiNet) conns() []downConn {
	m.hook.mu.RLock()
	defer m.hook.mu.RUnlock()
	out := make([]downConn, 0, len(m.hook.conns))
	for cl, u := range m.hook.conns {
		if cl.Closed() {
			continue
		}
		c := downConn{ref: cl, unit: u}
		for filter := range cl.State.Subscriptions.GetAll() {
			switch ch, _, ok := ownTopic(filter, u.UID); {
			case ok && ch == ChanConfig:
				c.config = append(c.config, filter)
			case ok && ch == ChanCmd:
				c.cmd = append(c.cmd, filter)
			}
		}
		out = append(out, c)
	}
	return out
}

func (m mochiNet) publish(topic string, payload []byte, retain bool) error {
	return m.srv.Publish(topic, payload, retain, 1) //nolint:wrapcheck // logged by the caller with context
}

func (m mochiNet) retain(topic string, payload []byte) {
	m.srv.Topics.RetainMessage(packets.Packet{
		FixedHeader: packets.FixedHeader{Type: packets.Publish, Qos: 1, Retain: true},
		TopicName:   topic,
		Payload:     payload,
		Created:     m.hook.clock.Now().Unix(),
	})
}

func (m mochiNet) drop(ref any) {
	if cl, ok := ref.(*mqtt.Client); ok {
		cl.Stop(errReallocated)
	}
}
