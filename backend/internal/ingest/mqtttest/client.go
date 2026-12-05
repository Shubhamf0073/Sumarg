// Package mqtttest is a minimal MQTT 3.1.1 client for tests of the embedded broker. It writes and reads raw packets
// with mochi's own codec, so tests need no client library (the simulator brings its own in M3.6).
package mqtttest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/mochi-mqtt/server/v2/packets"
)

// Client is one connection to the broker.
type Client struct {
	conn net.Conn
	r    *bufio.Reader
}

// Dial opens a TCP connection, or TLS when tc is not nil.
func Dial(addr string, tc *tls.Config) (*Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d := &net.Dialer{}
	var (
		c   net.Conn
		err error
	)
	if tc != nil {
		c, err = (&tls.Dialer{NetDialer: d, Config: tc}).DialContext(ctx, "tcp", addr)
	} else {
		c, err = d.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	return &Client{conn: c, r: bufio.NewReader(c)}, nil
}

// Conn is the underlying connection (e.g. for TLS connection state).
func (c *Client) Conn() net.Conn { return c.conn }

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// Connect describes a CONNECT packet. Zero values: MQTT 3.1.1, keep-alive 120, clean session false (docs/13 §1).
type Connect struct {
	ClientID, Username, Password string
	Version                      byte // 4 if 0
	Keepalive                    uint16
	NoKeepaliveDefault           bool // send Keepalive as given even when 0
	WillTopic                    string
	WillPayload                  []byte
	WillRetain                   bool
}

// Connect sends CONNECT and returns the CONNACK reason code (0 = accepted). A broker that closes the connection
// instead of answering returns an error.
func (c *Client) Connect(p Connect) (byte, error) {
	v := p.Version
	if v == 0 {
		v = 4
	}
	ka := p.Keepalive
	if ka == 0 && !p.NoKeepaliveDefault {
		ka = 120
	}
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Connect}, ProtocolVersion: v,
		Connect: packets.ConnectParams{ProtocolName: []byte("MQTT"), Keepalive: ka, ClientIdentifier: p.ClientID,
			UsernameFlag: p.Username != "", Username: []byte(p.Username),
			PasswordFlag: p.Password != "", Password: []byte(p.Password)}}
	if v == 3 {
		pk.Connect.ProtocolName = []byte("MQIsdp")
	}
	if p.WillTopic != "" {
		pk.Connect.WillFlag, pk.Connect.WillTopic, pk.Connect.WillPayload = true, p.WillTopic, p.WillPayload
		pk.Connect.WillQos, pk.Connect.WillRetain = 1, p.WillRetain
	}
	var buf bytes.Buffer
	if err := pk.ConnectEncode(&buf); err != nil {
		return 0, err
	}
	if err := c.write(buf.Bytes()); err != nil {
		return 0, err
	}
	ack, err := c.Read(10 * time.Second)
	if err != nil {
		return 0, err
	}
	if ack.FixedHeader.Type != packets.Connack {
		return 0, fmt.Errorf("mqtttest: got packet type %d, want CONNACK", ack.FixedHeader.Type)
	}
	return ack.ReasonCode, nil
}

// Subscribe sends SUBSCRIBE for one filter at QoS 1 and returns the SUBACK return code (0x80 = refused).
func (c *Client) Subscribe(id uint16, filter string) (byte, error) {
	codes, err := c.SubscribeMany(id, filter)
	if err != nil {
		return 0, err
	}
	return codes[0], nil
}

// SubscribeMany sends one SUBSCRIBE for several filters at QoS 1 and returns the SUBACK return codes in order.
func (c *Client) SubscribeMany(id uint16, filters ...string) ([]byte, error) {
	subs := make(packets.Subscriptions, 0, len(filters))
	for _, f := range filters {
		subs = append(subs, packets.Subscription{Filter: f, Qos: 1})
	}
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Subscribe, Qos: 1}, ProtocolVersion: 4,
		PacketID: id, Filters: subs}
	var buf bytes.Buffer
	if err := pk.SubscribeEncode(&buf); err != nil {
		return nil, err
	}
	if err := c.write(buf.Bytes()); err != nil {
		return nil, err
	}
	for {
		ack, err := c.Read(5 * time.Second)
		if err != nil {
			return nil, err
		}
		if ack.FixedHeader.Type == packets.Suback && ack.PacketID == id && len(ack.ReasonCodes) == len(filters) {
			return ack.ReasonCodes, nil
		}
	}
}

// Publish sends PUBLISH. For QoS 1 the id must be non-zero; read the PUBACK with Read.
func (c *Client) Publish(id uint16, topic string, payload []byte, qos byte, retain bool) error {
	pk := packets.Packet{FixedHeader: packets.FixedHeader{Type: packets.Publish, Qos: qos, Retain: retain},
		ProtocolVersion: 4, TopicName: topic, Payload: payload}
	if qos > 0 {
		pk.PacketID = id
	}
	var buf bytes.Buffer
	if err := pk.PublishEncode(&buf); err != nil {
		return err
	}
	return c.write(buf.Bytes())
}

// WaitPuback reads until the PUBACK for id arrives (true) or nothing more comes within wait (false).
func (c *Client) WaitPuback(id uint16, wait time.Duration) (bool, error) {
	for {
		pk, err := c.Read(wait)
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if pk.FixedHeader.Type == packets.Puback && pk.PacketID == id {
			return true, nil
		}
	}
}

// Read reads one packet (CONNACK, SUBACK, PUBACK or PUBLISH) within wait.
func (c *Client) Read(wait time.Duration) (packets.Packet, error) {
	if err := c.conn.SetReadDeadline(deadline(wait)); err != nil {
		return packets.Packet{}, err
	}
	b, err := c.r.ReadByte()
	if err != nil {
		return packets.Packet{}, err
	}
	var fh packets.FixedHeader
	if err := fh.Decode(b); err != nil {
		return packets.Packet{}, err
	}
	n, _, err := packets.DecodeLength(c.r)
	if err != nil {
		return packets.Packet{}, err
	}
	fh.Remaining = n
	body := make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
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
		err = fmt.Errorf("mqtttest: unexpected packet type %d", fh.Type)
	}
	return pk, err
}

func (c *Client) write(b []byte) error {
	if err := c.conn.SetWriteDeadline(deadline(5 * time.Second)); err != nil {
		return err
	}
	_, err := c.conn.Write(b)
	return err
}

// deadline is wall-clock time from now: socket deadlines can't use an injected clock.
func deadline(d time.Duration) time.Time {
	return time.Now().Add(d) //nolint:forbidigo // see above
}
