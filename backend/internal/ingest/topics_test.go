package ingest

import "testing"

func TestOwnTopic(t *testing.T) {
	const uid = "SB-1A2B3C"
	cases := []struct {
		topic   string
		channel string
		seq     uint64
		ok      bool
	}{
		{"v1/t/_pool/d/SB-1A2B3C/telemetry", ChanTelemetry, 0, true},
		{"v1/t/gj-01/d/SB-1A2B3C/status", ChanStatus, 0, true},
		{"v1/t/_pool/d/SB-1A2B3C/ack", ChanAck, 0, true},
		{"v1/t/_pool/d/SB-1A2B3C/config", ChanConfig, 0, true},
		{"v1/t/_pool/d/SB-1A2B3C/cmd", ChanCmd, 0, true},
		{"v1/t/_pool/d/SB-1A2B3C/photo/0", ChanPhoto, 0, true},
		{"v1/t/_pool/d/SB-1A2B3C/photo/4294967295", ChanPhoto, 4294967295, true},
		{"v1/t/_pool/d/SB-1A2B3C/photo/12345678901", "", 0, false}, // > 10 digits
		{"v1/t/_pool/d/SB-1A2B3C/photo/", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3C/photo/-1", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3C/photo", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3C/telemetry/1", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3C/telemetry/", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3C/other", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3D/telemetry", "", 0, false}, // another unit
		{"v1/t/_pool/d/sb-1a2b3c/telemetry", "", 0, false},
		{"v1/t/+/d/SB-1A2B3C/telemetry", "", 0, false},
		{"v1/t/#", "", 0, false},
		{"v1/t/_pool/d/+/cmd", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3C/#", "", 0, false},
		{"v1/t/_pool/d/SB-1A2B3C/+", "", 0, false},
		{"v1/t/A-UPPER/d/SB-1A2B3C/cmd", "", 0, false},
		{"v1/t/x/d/SB-1A2B3C/cmd", "", 0, false}, // tenant key too short
		{"v2/t/_pool/d/SB-1A2B3C/telemetry", "", 0, false},
		{"/v1/t/_pool/d/SB-1A2B3C/telemetry", "", 0, false},
		{"$SYS/broker/clients", "", 0, false},
		{"", "", 0, false},
	}
	for _, c := range cases {
		ch, seq, ok := ownTopic(c.topic, uid)
		if ch != c.channel || seq != c.seq || ok != c.ok {
			t.Errorf("%q: (%q, %d, %v), want (%q, %d, %v)", c.topic, ch, seq, ok, c.channel, c.seq, c.ok)
		}
	}
	for ch, want := range map[string][2]bool{ChanTelemetry: {true, false}, ChanStatus: {true, false},
		ChanAck: {true, false}, ChanPhoto: {true, false}, ChanConfig: {false, true}, ChanCmd: {false, true}} {
		if mayPublish(ch) != want[0] || maySubscribe(ch) != want[1] {
			t.Errorf("%s: publish %v subscribe %v", ch, mayPublish(ch), maySubscribe(ch))
		}
	}
}
