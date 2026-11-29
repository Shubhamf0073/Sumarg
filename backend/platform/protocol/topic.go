package protocol

import (
	"fmt"
	"regexp"
	"strconv"
)

// Topic is a parsed MQTT topic: v{Version}/t/{TenantKey}/d/{DeviceID}/{Channel}, or …/photo/{PhotoSeq}.
type Topic struct {
	Version   int
	TenantKey string
	DeviceID  string
	Channel   string
	PhotoSeq  uint64 // Channel "photo" only: the seq of the TAP event the JPEG belongs to
}

var topicRE = regexp.MustCompile(
	`^v1/t/([a-z0-9_-]{2,32})/d/(SB-[0-9A-F]{6})/(telemetry|status|ack|config|cmd|photo/([0-9]{1,10}))$`)

// ParseTopic accepts only v1 topics from docs/13 §2 with a valid tenant key and unit uid (SB-XXXXXX).
func ParseTopic(s string) (Topic, error) {
	m := topicRE.FindStringSubmatch(s)
	if m == nil {
		return Topic{}, fmt.Errorf("protocol: unsupported topic %q", s)
	}
	t := Topic{Version: 1, TenantKey: m[1], DeviceID: m[2], Channel: m[3]}
	if m[4] != "" {
		n, err := strconv.ParseUint(m[4], 10, 64)
		if err != nil {
			return Topic{}, fmt.Errorf("protocol: unsupported topic %q", s)
		}
		t.Channel, t.PhotoSeq = "photo", n
	}
	return t, nil
}

// String renders the topic back to its MQTT form.
func (t Topic) String() string {
	if t.Channel == "photo" {
		return fmt.Sprintf("v%d/t/%s/d/%s/photo/%d", t.Version, t.TenantKey, t.DeviceID, t.PhotoSeq)
	}
	return fmt.Sprintf("v%d/t/%s/d/%s/%s", t.Version, t.TenantKey, t.DeviceID, t.Channel)
}

// Kind maps the topic channel to the schema kind used by Validate ("cmd" -> "command"). A photo is a binary JPEG
// with no schema.
func (t Topic) Kind() string {
	if t.Channel == "cmd" {
		return "command"
	}
	return t.Channel
}
