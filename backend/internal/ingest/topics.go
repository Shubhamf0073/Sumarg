package ingest

import (
	"regexp"
	"strconv"
	"strings"
)

// Channels on a unit's own topics (docs/13 §2). Up = the unit publishes, down = the unit subscribes.
const (
	ChanTelemetry = "telemetry"
	ChanStatus    = "status"
	ChanAck       = "ack"
	ChanPhoto     = "photo" // v1/t/{tk}/d/{id}/photo/{seq}
	ChanConfig    = "config"
	ChanCmd       = "cmd"
)

var (
	uidRE = regexp.MustCompile(`^SB-[0-9A-F]{6}$`)   // bus_units.uid
	tkRE  = regexp.MustCompile(`^[a-z0-9_-]{2,32}$`) // tenant key or "_pool"; never trusted, never a wildcard
	seqRE = regexp.MustCompile(`^[0-9]{1,10}$`)
)

// ownTopic reports which channel topic is on, if topic is one of uid's own topics:
// v1/t/{tk}/d/{uid}/{channel} or v1/t/{tk}/d/{uid}/photo/{seq}. The {tk} segment is only checked for shape: the
// tenant always comes from bus_units (invariant 1). Wildcards never match, so a subscribe filter passes only when
// it names exactly one of the unit's topics.
func ownTopic(topic, uid string) (channel string, seq uint64, ok bool) {
	p := strings.Split(topic, "/")
	if len(p) < 6 || len(p) > 7 || p[0] != "v1" || p[1] != "t" || !tkRE.MatchString(p[2]) || p[3] != "d" ||
		p[4] != uid {
		return "", 0, false
	}
	if len(p) == 7 {
		if p[5] != ChanPhoto || !seqRE.MatchString(p[6]) {
			return "", 0, false
		}
		n, err := strconv.ParseUint(p[6], 10, 64)
		if err != nil {
			return "", 0, false
		}
		return ChanPhoto, n, true
	}
	switch p[5] {
	case ChanTelemetry, ChanStatus, ChanAck, ChanConfig, ChanCmd:
		return p[5], 0, true
	}
	return "", 0, false
}

// mayPublish: a unit publishes telemetry, status, ack and photos on its own topics only.
func mayPublish(channel string) bool {
	switch channel {
	case ChanTelemetry, ChanStatus, ChanAck, ChanPhoto:
		return true
	}
	return false
}

// maySubscribe: a unit subscribes to its own config and cmd only.
func maySubscribe(channel string) bool { return channel == ChanConfig || channel == ChanCmd }
