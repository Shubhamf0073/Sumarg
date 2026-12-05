// Package mqttc is the simulator's MQTT 3.1.1 client: just what a unit does (docs/13 §1) — CONNECT with a Last Will,
// SUBSCRIBE, QoS 1 PUBLISH that waits for its PUBACK, receiving config/cmd, keep-alive, and losing the signal (closing
// the socket without DISCONNECT). Packets are written and read with mochi's codec (already a dependency of the
// backend), so the simulator needs no client library.
package mqttc

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/mochi-mqtt/server/v2/packets"
)

// Options say where to connect and as whom.
type Options struct {
	Addr        string      // host:port
	TLS         *tls.Config // nil = plain TCP (dev listener on localhost only)
	ClientID    string
	Username    string
	Password    string
	WillTopic   string
	WillPayload []byte
	Keepalive   uint16 // seconds; 0 = 120 (docs/13 §1)
}

// Message is a PUBLISH the broker sent the unit.
type Message struct {
	Topic   string
	Payload []byte
	Retain  bool
}

// Client is one connection.
type Client struct {
	conn net.Conn
	wmu  sync.Mutex

	mu      sync.Mutex
	nextID  uint16
	pubacks map[uint16]chan struct{}
	subacks map[uint16]chan []byte
	err     error

	inbox chan Message
	done  chan struct{}
}

// ErrRefused is a CONNACK with a non-zero return code.
var ErrRefused = errors.New("mqttc: connection refused")

// Dial connects and sends CONNECT (MQTT 3.1.1, clean session false, the Last Will retained at QoS 1).
func Dial(ctx context.Context, o Options) (*Client, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", o.Addr)
	if err != nil {
		return nil, fmt.Errorf("mqttc: %w", err)
	}
	if o.TLS != nil {
		tc := tls.Client(conn, o.TLS)
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("mqttc: tls: %w", err)
		}
		conn = tc
	}
	ka := o.Keepalive
	if ka == 0 {
		ka = 120
	}
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Connect}, ProtocolVersion: 4,
		Connect: packets.ConnectParams{ProtocolName: []byte("MQTT"), Keepalive: ka, ClientIdentifier: o.ClientID,
			UsernameFlag: o.Username != "", Username: []byte(o.Username),
			PasswordFlag: o.Password != "", Password: []byte(o.Password)}}
	if o.WillTopic != "" {
		pk.Connect.WillFlag, pk.Connect.WillTopic, pk.Connect.WillPayload = true, o.WillTopic, o.WillPayload
		pk.Connect.WillQos, pk.Connect.WillRetain = 1, true
	}
	var buf bytes.Buffer
	if err := pk.ConnectEncode(&buf); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("mqttc: %w", err)
	}
	r := bufio.NewReader(conn)
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if _, err := conn.Write(buf.Bytes()); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("mqttc: %w", err)
	}
	ack, err := read(r)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("mqttc: connack: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	if ack.FixedHeader.Type != packets.Connack {
		_ = conn.Close()
		return nil, fmt.Errorf("mqttc: got packet type %d, want CONNACK", ack.FixedHeader.Type)
	}
	if ack.ReasonCode != 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("%w (code %#x)", ErrRefused, ack.ReasonCode)
	}
	c := &Client{conn: conn, pubacks: map[uint16]chan struct{}{}, subacks: map[uint16]chan []byte{},
		inbox: make(chan Message, 64), done: make(chan struct{})}
	go c.readLoop(r)
	go c.pingLoop(time.Duration(ka) * time.Second / 2)
	return c, nil
}

// Inbox delivers the broker's publishes (config, cmd). It is closed when the connection ends.
func (c *Client) Inbox() <-chan Message { return c.inbox }

// Done is closed when the connection ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err is why the connection ended (nil while open).
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Client) id() uint16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	if c.nextID == 0 {
		c.nextID = 1
	}
	return c.nextID
}

// Subscribe subscribes to the filters at QoS 1 and returns the SUBACK return codes (0x80 = refused).
func (c *Client) Subscribe(ctx context.Context, filters ...string) ([]byte, error) {
	id := c.id()
	subs := make(packets.Subscriptions, 0, len(filters))
	for _, f := range filters {
		subs = append(subs, packets.Subscription{Filter: f, Qos: 1})
	}
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Subscribe, Qos: 1}, ProtocolVersion: 4,
		PacketID: id, Filters: subs}
	var buf bytes.Buffer
	if err := pk.SubscribeEncode(&buf); err != nil {
		return nil, fmt.Errorf("mqttc: %w", err)
	}
	ch := make(chan []byte, 1)
	c.mu.Lock()
	c.subacks[id] = ch
	c.mu.Unlock()
	if err := c.write(buf.Bytes()); err != nil {
		return nil, err
	}
	select {
	case codes := <-ch:
		return codes, nil
	case <-c.done:
		return nil, c.closedErr()
	case <-ctx.Done():
		return nil, fmt.Errorf("mqttc: subscribe: %w", ctx.Err())
	}
}

// Publish sends a QoS 1 PUBLISH and waits for its PUBACK. Ingest stores a message before acknowledging it, so a
// PUBACK means the platform has it; a withheld PUBACK (refused or not stored) ends in ctx's error.
func (c *Client) Publish(ctx context.Context, topic string, payload []byte, retain bool) error {
	id := c.id()
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Publish, Qos: 1, Retain: retain},
		ProtocolVersion: 4, TopicName: topic, PacketID: id, Payload: payload}
	var buf bytes.Buffer
	if err := pk.PublishEncode(&buf); err != nil {
		return fmt.Errorf("mqttc: %w", err)
	}
	ch := make(chan struct{}, 1)
	c.mu.Lock()
	c.pubacks[id] = ch
	c.mu.Unlock()
	if err := c.write(buf.Bytes()); err != nil {
		return err
	}
	select {
	case <-ch:
		return nil
	case <-c.done:
		return c.closedErr()
	case <-ctx.Done():
		return fmt.Errorf("mqttc: no PUBACK for %s: %w", topic, ctx.Err())
	}
}

// Drop loses the signal: the socket closes without DISCONNECT, so the broker publishes the Last Will.
func (c *Client) Drop() {
	_ = c.conn.Close()
	<-c.done
}

// Disconnect sends DISCONNECT and closes (no Last Will).
func (c *Client) Disconnect() {
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Disconnect}, ProtocolVersion: 4}
	var buf bytes.Buffer
	if err := pk.DisconnectEncode(&buf); err == nil {
		_ = c.write(buf.Bytes())
	}
	_ = c.conn.Close()
	<-c.done
}

func (c *Client) closedErr() error {
	if err := c.Err(); err != nil {
		return err
	}
	return errors.New("mqttc: connection closed")
}

func (c *Client) write(b []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.conn.Write(b); err != nil {
		return fmt.Errorf("mqttc: write: %w", err)
	}
	return nil
}

func (c *Client) readLoop(r *bufio.Reader) {
	defer func() {
		close(c.done)
		close(c.inbox)
	}()
	for {
		pk, err := read(r)
		if err != nil {
			c.mu.Lock()
			c.err = fmt.Errorf("mqttc: read: %w", err)
			c.mu.Unlock()
			_ = c.conn.Close()
			return
		}
		switch pk.FixedHeader.Type {
		case packets.Puback:
			c.mu.Lock()
			ch := c.pubacks[pk.PacketID]
			delete(c.pubacks, pk.PacketID)
			c.mu.Unlock()
			if ch != nil {
				ch <- struct{}{}
			}
		case packets.Suback:
			c.mu.Lock()
			ch := c.subacks[pk.PacketID]
			delete(c.subacks, pk.PacketID)
			c.mu.Unlock()
			if ch != nil {
				ch <- pk.ReasonCodes
			}
		case packets.Publish:
			if pk.FixedHeader.Qos > 0 {
				ack := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Puback}, ProtocolVersion: 4,
					PacketID: pk.PacketID}
				var buf bytes.Buffer
				if err := ack.PubackEncode(&buf); err == nil {
					_ = c.write(buf.Bytes())
				}
			}
			select {
			case c.inbox <- Message{Topic: pk.TopicName, Payload: pk.Payload, Retain: pk.FixedHeader.Retain}:
			default: // nobody reading: the unit only needs the latest config
			}
		}
	}
}

func (c *Client) pingLoop(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Pingreq}, ProtocolVersion: 4}
	var buf bytes.Buffer
	_ = pk.PingreqEncode(&buf)
	for {
		select {
		case <-c.done:
			return
		case <-t.C:
			_ = c.write(buf.Bytes())
		}
	}
}

func read(r *bufio.Reader) (packets.Packet, error) {
	b, err := r.ReadByte()
	if err != nil {
		return packets.Packet{}, err
	}
	var fh packets.FixedHeader
	if err := fh.Decode(b); err != nil {
		return packets.Packet{}, err
	}
	n, _, err := packets.DecodeLength(r)
	if err != nil {
		return packets.Packet{}, err
	}
	fh.Remaining = n
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return packets.Packet{}, err
	}
	pk := packets.Packet{FixedHeader: fh, ProtocolVersion: 4}
	switch fh.Type {
	case packets.Connack:
		err = pk.ConnackDecode(body)
	case packets.Suback:
		err = pk.SubackDecode(body)
	case packets.Puback:
		err = pk.PubackDecode(body)
	case packets.Publish:
		err = pk.PublishDecode(body)
	case packets.Pingresp:
	default:
		err = fmt.Errorf("unexpected packet type %d", fh.Type)
	}
	return pk, err
}
