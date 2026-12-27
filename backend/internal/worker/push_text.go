package worker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// pushLate: an event older than this when it is sent says "(delayed update)" (docs/05 §6).
const pushLate = 10 * time.Minute

// pushFacts is what the queued rows put in data (queries: QueueBoardingNotices, QueueDelayPush, QueueApproachPush,
// QueueTripCancelled, QueueTripStarted*, QueueFromSchoolStarted, QueueArrivedSchool*, QueueAbsenceAck, QueueRequestUpdate; staff alerts are English only and use the stored text).
type pushFacts struct {
	At          *time.Time `json:"at"`
	FirstName   string     `json:"first_name"`
	Bus         string     `json:"bus"`
	Route       *string    `json:"route"`
	Stop        *string    `json:"stop"`
	LateMin     *int       `json:"late_min"`
	Min         *int       `json:"min"`
	ServiceDate string     `json:"service_date"`
	Holiday     bool       `json:"holiday"`
	Reason      *string    `json:"reason"`
	Direction   string     `json:"direction"`
	ByStudent   bool       `json:"by_student"`
	Cancelled   bool       `json:"cancelled"`
	Kind        string     `json:"kind"`
	Decision    string     `json:"decision"`
}

// pushLang is one language's texts. Bus labels, stop and route names and a school's cancel reason stay as the
// school typed them. The Gujarati and Hindi wording wants a native speaker's check before launch.
type pushLang struct {
	boardedT, alightedT, delayT, approachT, cancelT string
	startedT, arrivedT, absenceT, absenceCancelT    string
	byStudent                                       string
	absence                                         func(name, direction, date string) string
	absenceCancel                                   func(name, direction, date string) string
	started                                         func(busRoute string) string
	arrived                                         func(bus, at string) string
	boarded                                         func(name, bus, at string) string
	alightedAt                                      func(name, stop, at string) string
	alightedBus                                     func(name, bus, at string) string
	delay                                           func(bus string, min int) string
	approach                                        func(bus, stop string, min int) string
	cancelToday                                     func(busRoute, reason string) string
	cancelOn                                        func(busRoute, date, reason string) string
	holiday, cancelled, delayed                     string
	// request: a parent request approved (ok) or declined, by kind (stop_change, pickup_person, contact, other).
	request func(name, kind string, ok bool) (title, body string)
}

var pushLangs = map[string]pushLang{
	"en": {
		boardedT: "On the bus", alightedT: "Off the bus", delayT: "Bus running late", approachT: "Bus nearby",
		cancelT: "Bus not running", startedT: "Bus started", arrivedT: "Reached school",
		absenceT: "Absence noted", absenceCancelT: "Absence cancelled", byStudent: " (marked by student)",
		absence: func(n, dir, d string) string {
			switch dir {
			case "to_school":
				return "Noted: " + n + " won't take the bus to school on " + d
			case "from_school":
				return "Noted: " + n + " won't take the bus home on " + d
			}
			return "Noted: " + n + " won't travel on " + d
		},
		absenceCancel: func(n, dir, d string) string {
			switch dir {
			case "to_school":
				return "Cancelled: " + n + " is back on the bus to school on " + d
			case "from_school":
				return "Cancelled: " + n + " is back on the bus home on " + d
			}
			return "Cancelled: " + n + " is back on the bus on " + d
		},
		started:     func(br string) string { return br + " has started" },
		arrived:     func(b, at string) string { return b + " reached school at " + at },
		boarded:     func(n, b, at string) string { return n + " boarded " + b + " at " + at },
		alightedAt:  func(n, s, at string) string { return n + " got off at " + s + " at " + at },
		alightedBus: func(n, b, at string) string { return n + " got off " + b + " at " + at },
		delay:       func(b string, m int) string { return fmt.Sprintf("%s is running ~%d min late", b, m) },
		approach:    func(b, s string, m int) string { return fmt.Sprintf("%s is about %d min from %s", b, m, s) },
		cancelToday: func(br, r string) string { return br + " won't run today: " + r },
		cancelOn:    func(br, d, r string) string { return br + " won't run on " + d + ": " + r },
		holiday:     "school holiday", cancelled: "cancelled", delayed: " (delayed update)",
		// request_update in English is the stored text (QueueRequestUpdate).
		request: func(string, string, bool) (string, string) { return "", "" },
	},
	"gu": {
		boardedT: "બસમાં બેઠા", alightedT: "બસમાંથી ઉતર્યા", delayT: "બસ મોડી છે", approachT: "બસ નજીક છે",
		cancelT: "બસ નહીં ચાલે", startedT: "બસ નીકળી", arrivedT: "શાળાએ પહોંચી",
		absenceT: "ગેરહાજરી નોંધી", absenceCancelT: "ગેરહાજરી રદ", byStudent: " (વિદ્યાર્થી દ્વારા નોંધાયેલ)",
		absence: func(n, dir, d string) string {
			switch dir {
			case "to_school":
				return "નોંધ્યું: " + n + " " + d + " ના રોજ શાળાએ જવા બસમાં નહીં આવે"
			case "from_school":
				return "નોંધ્યું: " + n + " " + d + " ના રોજ ઘરે આવવા બસમાં નહીં આવે"
			}
			return "નોંધ્યું: " + n + " " + d + " ના રોજ બસમાં નહીં આવે"
		},
		absenceCancel: func(n, dir, d string) string {
			switch dir {
			case "to_school":
				return "રદ કર્યું: " + n + " " + d + " ના રોજ શાળાએ જવા ફરી બસમાં આવશે"
			case "from_school":
				return "રદ કર્યું: " + n + " " + d + " ના રોજ ઘરે આવવા ફરી બસમાં આવશે"
			}
			return "રદ કર્યું: " + n + " " + d + " ના રોજ ફરી બસમાં આવશે"
		},
		started: func(br string) string { return br + " નીકળી ગઈ છે" },
		arrived: func(b, at string) string {
			return b + " " + at + " વાગ્યે શાળાએ પહોંચી"
		},
		boarded: func(n, b, at string) string {
			return n + " " + at + " વાગ્યે " + b + " માં બેઠા"
		},
		alightedAt: func(n, s, at string) string {
			return n + " " + at + " વાગ્યે " + s + " પર ઉતર્યા"
		},
		alightedBus: func(n, b, at string) string {
			return n + " " + at + " વાગ્યે " + b + " માંથી ઉતર્યા"
		},
		delay: func(b string, m int) string {
			return fmt.Sprintf("%s લગભગ %d મિનિટ મોડી ચાલી રહી છે", b, m)
		},
		approach: func(b, s string, m int) string {
			return fmt.Sprintf("%s, %s થી લગભગ %d મિનિટ દૂર છે", b, s, m)
		},
		cancelToday: func(br, r string) string { return br + " આજે નહીં ચાલે: " + r },
		cancelOn: func(br, d, r string) string {
			return br + " " + d + " ના રોજ નહીં ચાલે: " + r
		},
		holiday: "શાળામાં રજા", cancelled: "રદ", delayed: " (મોડી માહિતી)",
		request: func(n, k string, ok bool) (string, string) {
			what := map[string]string{"stop_change": "સ્ટોપ બદલવાની", "pickup_person": "લેવા આવનાર વ્યક્તિ બદલવાની",
				"contact": "સંપર્ક બદલવાની"}[k]
			if ok {
				return "વિનંતી મંજૂર", tidy(n + " માટેની " + what + " વિનંતી શાળાએ મંજૂર કરી.")
			}
			return "વિનંતી નામંજૂર", tidy(n + " માટેની " + what + " વિનંતી શાળાએ નામંજૂર કરી.")
		},
	},
	"hi": {
		boardedT: "बस में सवार", alightedT: "बस से उतरे", delayT: "बस देर से चल रही है", approachT: "बस पास है",
		cancelT: "बस नहीं चलेगी", startedT: "बस चल पड़ी", arrivedT: "स्कूल पहुँची",
		absenceT: "अनुपस्थिति दर्ज", absenceCancelT: "अनुपस्थिति रद्द", byStudent: " (छात्र द्वारा दर्ज)",
		absence: func(n, dir, d string) string {
			switch dir {
			case "to_school":
				return "दर्ज किया: " + n + " " + d + " को स्कूल जाने के लिए बस में नहीं आएँगे"
			case "from_school":
				return "दर्ज किया: " + n + " " + d + " को घर आने के लिए बस में नहीं आएँगे"
			}
			return "दर्ज किया: " + n + " " + d + " को बस में नहीं आएँगे"
		},
		absenceCancel: func(n, dir, d string) string {
			switch dir {
			case "to_school":
				return "रद्द किया: " + n + " " + d + " को स्कूल जाने के लिए फिर बस में आएँगे"
			case "from_school":
				return "रद्द किया: " + n + " " + d + " को घर आने के लिए फिर बस में आएँगे"
			}
			return "रद्द किया: " + n + " " + d + " को फिर बस में आएँगे"
		},
		started: func(br string) string { return br + " चल पड़ी है" },
		arrived: func(b, at string) string { return b + " " + at + " बजे स्कूल पहुँची" },
		boarded: func(n, b, at string) string {
			return n + " " + at + " बजे " + b + " में सवार हुए"
		},
		alightedAt:  func(n, s, at string) string { return n + " " + at + " बजे " + s + " पर उतरे" },
		alightedBus: func(n, b, at string) string { return n + " " + at + " बजे " + b + " से उतरे" },
		delay: func(b string, m int) string {
			return fmt.Sprintf("%s लगभग %d मिनट देरी से चल रही है", b, m)
		},
		approach: func(b, s string, m int) string {
			return fmt.Sprintf("%s, %s से लगभग %d मिनट दूर है", b, s, m)
		},
		cancelToday: func(br, r string) string { return br + " आज नहीं चलेगी: " + r },
		cancelOn:    func(br, d, r string) string { return br + " " + d + " को नहीं चलेगी: " + r },
		holiday:     "स्कूल की छुट्टी", cancelled: "रद्द", delayed: " (देर से मिली सूचना)",
		request: func(n, k string, ok bool) (string, string) {
			what := map[string]string{"stop_change": "स्टॉप बदलने का", "pickup_person": "लेने वाले व्यक्ति को बदलने का",
				"contact": "संपर्क बदलने का"}[k]
			if ok {
				return "अनुरोध स्वीकार", tidy(n + " के लिए " + what + " अनुरोध स्कूल ने स्वीकार किया.")
			}
			return "अनुरोध अस्वीकार", tidy(n + " के लिए " + what + " अनुरोध स्कूल ने अस्वीकार किया.")
		},
	},
}

// RenderPush is a queued row's title and body in lang (docs/05 §6): from the row's facts, or its stored English text
// when the language is English, the event has no template (staff alerts) or a fact is missing. An event older than
// 10 min at now (data.at, else when it was queued) ends with "(delayed update)".
func RenderPush(event, lang, title, body string, data []byte, created, now time.Time) (string, string) {
	var f pushFacts
	_ = json.Unmarshal(data, &f) // a field that doesn't parse is just missing
	l, ok := pushLangs[lang]
	if !ok {
		l, lang = pushLangs["en"], "en"
	}
	if lang != "en" {
		if t, b, ok := l.render(event, f, now); ok {
			title, body = t, b
		}
	}
	at := created
	if f.At != nil {
		at = *f.At
	}
	if now.Sub(at) > pushLate {
		body += l.delayed
	}
	return title, body
}

func (l pushLang) render(event string, f pushFacts, now time.Time) (string, string, bool) {
	switch event {
	case "boarded", "alighted":
		if f.FirstName == "" || f.Bus == "" || f.At == nil {
			return "", "", false
		}
		at := f.At.In(clock.IST).Format("3:04 PM")
		if event == "boarded" {
			return l.boardedT, l.boarded(f.FirstName, f.Bus, at), true
		}
		if f.Stop != nil && *f.Stop != "" {
			return l.alightedT, l.alightedAt(f.FirstName, *f.Stop, at), true
		}
		return l.alightedT, l.alightedBus(f.FirstName, f.Bus, at), true
	case "delay":
		if f.Bus == "" || f.LateMin == nil {
			return "", "", false
		}
		return l.delayT, l.delay(f.Bus, *f.LateMin), true
	case "approaching":
		if f.Bus == "" || f.Stop == nil || f.Min == nil {
			return "", "", false
		}
		return l.approachT, l.approach(f.Bus, *f.Stop, *f.Min), true
	case "trip_started":
		if f.Bus == "" {
			return "", "", false
		}
		br := f.Bus
		if f.Route != nil && *f.Route != "" {
			br += " (" + *f.Route + ")"
		}
		return l.startedT, l.started(br), true
	case "arrived_school":
		if f.Bus == "" || f.At == nil {
			return "", "", false
		}
		return l.arrivedT, l.arrived(f.Bus, f.At.In(clock.IST).Format("3:04 PM")), true
	case "absence_ack":
		day, err := time.ParseInLocation(time.DateOnly, f.ServiceDate, clock.IST)
		if f.FirstName == "" || err != nil {
			return "", "", false
		}
		t, b := l.absenceT, l.absence(f.FirstName, f.Direction, day.Format("2 Jan"))
		if f.Cancelled {
			t, b = l.absenceCancelT, l.absenceCancel(f.FirstName, f.Direction, day.Format("2 Jan"))
		}
		if f.ByStudent {
			b += l.byStudent
		}
		return t, b, true
	case "request_update":
		if f.FirstName == "" || (f.Decision != "approved" && f.Decision != "rejected") {
			return "", "", false
		}
		t, b := l.request(f.FirstName, f.Kind, f.Decision == "approved")
		return t, b, t != ""
	case "trip_cancelled":
		day, err := time.ParseInLocation(time.DateOnly, f.ServiceDate, clock.IST)
		if f.Bus == "" || err != nil {
			return "", "", false
		}
		br := f.Bus
		if f.Route != nil && *f.Route != "" {
			br += " (" + *f.Route + ")"
		}
		reason := l.cancelled
		switch {
		case f.Holiday:
			reason = l.holiday
		case f.Reason != nil && *f.Reason != "":
			reason = *f.Reason
		}
		if day.Format(time.DateOnly) == now.In(clock.IST).Format(time.DateOnly) {
			return l.cancelT, l.cancelToday(br, reason), true
		}
		return l.cancelT, l.cancelOn(br, day.Format("2 Jan"), reason), true
	}
	return "", "", false
}

// tidy collapses runs of spaces (a template whose optional word is empty).
func tidy(s string) string { return strings.Join(strings.Fields(s), " ") }

// pushDataKeys: the only facts that go to the device, as the app's deep link (docs/07 §3: no names, no positions).
var pushDataKeys = []string{"screen", "trip_id", "student_id", "stop_id", "alert_id"}

// pushData is the FCM data map for a row: its deep link plus the event and the row id.
func pushData(event string, id int64, data []byte) map[string]string {
	out := map[string]string{"event": event, "notification_id": strconv.FormatInt(id, 10)}
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return out
	}
	for _, k := range pushDataKeys {
		v, ok := m[k]
		if !ok || bytes.Equal(v, []byte("null")) {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			out[k] = s
			continue
		}
		var n json.Number
		if json.Unmarshal(v, &n) == nil {
			out[k] = n.String()
		}
	}
	return out
}

// pushChannel is the Android channel and urgency of an event.
func pushChannel(event string) (string, bool) {
	switch event {
	case "sos":
		return pushChannelSOS, true
	case "alert":
		return pushChannelAlerts, false
	}
	return pushChannelTrip, false
}
