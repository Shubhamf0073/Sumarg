package worker

import (
	"strings"
	"testing"
	"time"
)

// TestRenderPush (docs/05 §6): English keeps the queued text; Gujarati and Hindi are rendered from data; a missing
// fact or an event without a template falls back to English; "(delayed update)" after 10 min in each language.
func TestRenderPush(t *testing.T) {
	now := time.Date(2026, 12, 16, 2, 20, 0, 0, time.UTC) // 07:50 IST
	recent := now.Add(-time.Minute)
	board := `{"screen":"child","student_id":7,"at":"2026-12-16T02:12:00.123456+00:00","bus":"Bus 12",` +
		`"first_name":"Aarav","kind":"board","stop":null}`
	alightStop := `{"at":"2026-12-16T02:19:00+00:00","bus":"Bus 12","first_name":"Aarav","stop":"Maple Street"}`
	alightNoStop := `{"at":"2026-12-16T02:19:00+00:00","bus":"Bus 12","first_name":"Aarav","stop":null}`
	delay := `{"screen":"tracking","trip_id":4,"stop_id":9,"late_min":12,"bus":"Bus 12","route":"R-03"}`
	approach := `{"screen":"tracking","trip_id":4,"stop_id":9,"min":5,"bus":"Bus 12","stop":"Maple Street"}`
	cancelToday := `{"bus":"Bus 12","route":"R-03","service_date":"2026-12-16","holiday":false,"reason":"Bus breakdown"}`
	cancelHoliday := `{"bus":"Bus 12","route":"R-03","service_date":"2026-12-03","holiday":true,"reason":"holiday"}`
	cancelNone := `{"bus":"Bus 12","route":"R-03","service_date":"2026-12-17","holiday":false,"reason":null}`

	cases := []struct {
		name, event, lang, data string
		created                 time.Time
		title, body             string
	}{
		{"en keeps stored text", "boarded", "en", board, recent, "STORED", "stored body"},
		{"unknown language → English", "boarded", "fr", board, recent, "STORED", "stored body"},
		{"gu boarded (data.at 8 min ago: not late)", "boarded", "gu", board, recent, "બસમાં બેઠા",
			"Aarav 7:42 AM વાગ્યે Bus 12 માં બેઠા"},
		{"hi boarded", "boarded", "hi", board, recent, "बस में सवार", "Aarav 7:42 AM बजे Bus 12 में सवार हुए"},
		{"hi alighted at a stop", "alighted", "hi", alightStop, recent, "बस से उतरे", "Aarav 7:49 AM बजे Maple Street पर उतरे"},
		{"gu alighted, no stop", "alighted", "gu", alightNoStop, recent, "બસમાંથી ઉતર્યા",
			"Aarav 7:49 AM વાગ્યે Bus 12 માંથી ઉતર્યા"},
		{"hi delay", "delay", "hi", delay, recent, "बस देर से चल रही है", "Bus 12 लगभग 12 मिनट देरी से चल रही है"},
		{"gu approaching", "approaching", "gu", approach, recent, "બસ નજીક છે", "Bus 12, Maple Street થી લગભગ 5 મિનિટ દૂર છે"},
		{"hi cancelled today with reason", "trip_cancelled", "hi", cancelToday, recent, "बस नहीं चलेगी",
			"Bus 12 (R-03) आज नहीं चलेगी: Bus breakdown"},
		{"gu holiday on another day", "trip_cancelled", "gu", cancelHoliday, recent, "બસ નહીં ચાલે",
			"Bus 12 (R-03) 3 Dec ના રોજ નહીં ચાલે: શાળામાં રજા"},
		{"hi no reason", "trip_cancelled", "hi", cancelNone, recent, "बस नहीं चलेगी", "Bus 12 (R-03) 17 Dec को नहीं चलेगी: रद्द"},
		{"gu trip started", "trip_started", "gu",
			`{"screen":"tracking","trip_id":4,"at":"2026-12-16T02:15:00+00:00","bus":"Bus 12","route":"R-03"}`, recent,
			"બસ નીકળી", "Bus 12 (R-03) નીકળી ગઈ છે"},
		{"hi trip started, no route", "trip_started", "hi", `{"bus":"Bus 12","route":null}`, recent,
			"बस चल पड़ी", "Bus 12 चल पड़ी है"},
		{"hi arrived school", "arrived_school", "hi",
			`{"screen":"home","trip_id":4,"at":"2026-12-16T02:18:00+00:00","bus":"Bus 12"}`, recent,
			"स्कूल पहुँची", "Bus 12 7:48 AM बजे स्कूल पहुँची"},
		{"gu absence both ways", "absence_ack", "gu",
			`{"screen":"child","student_id":7,"first_name":"Aarav","service_date":"2026-12-21","direction":"both",` +
				`"at":"2026-12-16T02:19:00+00:00"}`, recent, "ગેરહાજરી નોંધી", "નોંધ્યું: Aarav 21 Dec ના રોજ બસમાં નહીં આવે"},
		{"hi absence from school", "absence_ack", "hi",
			`{"first_name":"Aarav","service_date":"2026-12-16","direction":"from_school","at":"2026-12-16T02:19:00+00:00"}`,
			recent, "अनुपस्थिति दर्ज", "दर्ज किया: Aarav 16 Dec को घर आने के लिए बस में नहीं आएँगे"},
		{"gu student self-absence attribution", "absence_ack", "gu",
			`{"first_name":"Aarav","service_date":"2026-12-21","direction":"to_school","by_student":true,"at":"2026-12-16T02:19:00+00:00"}`,
			recent, "ગેરહાજરી નોંધી", "નોંધ્યું: Aarav 21 Dec ના રોજ શાળાએ જવા બસમાં નહીં આવે (વિદ્યાર્થી દ્વારા નોંધાયેલ)"},
		{"hi student self-absence cancelled attribution", "absence_ack", "hi",
			`{"first_name":"Aarav","service_date":"2026-12-21","direction":"both","by_student":true,"cancelled":true,"at":"2026-12-16T02:19:00+00:00"}`,
			recent, "अनुपस्थिति रद्द", "रद्द किया: Aarav 21 Dec को फिर बस में आएँगे (छात्र द्वारा दर्ज)"},
		{"absence, no date → English", "absence_ack", "hi", `{"first_name":"Aarav"}`, recent, "STORED", "stored body"},
		{"gu other request approved", "request_update", "gu", `{"first_name":"Aarav","kind":"other","decision":"approved"}`,
			recent, "વિનંતી મંજૂર", "Aarav માટેની વિનંતી શાળાએ મંજૂર કરી."},
		{"hi contact request declined", "request_update", "hi", `{"first_name":"Aarav","kind":"contact","decision":"rejected"}`,
			recent, "अनुरोध अस्वीकार", "Aarav के लिए संपर्क बदलने का अनुरोध स्कूल ने अस्वीकार किया."},
		{"request, no decision → stored", "request_update", "hi", `{"first_name":"Aarav","kind":"contact"}`, recent,
			"STORED", "stored body"},
		{"gu arrived, no time → English", "arrived_school", "gu", `{"bus":"Bus 12"}`, recent, "STORED", "stored body"},
		{"staff alert: no template", "alert", "gu", `{"screen":"alert","alert_id":3}`, recent, "STORED", "stored body"},
		{"missing fact → English", "delay", "gu", `{"bus":"Bus 12"}`, recent, "STORED", "stored body"},
		{"bad JSON → English", "delay", "hi", `{`, recent, "STORED", "stored body"},
		{"en late by created_at", "delay", "en", delay, now.Add(-11 * time.Minute), "STORED", "stored body (delayed update)"},
		{"hi late by data.at", "boarded", "hi", `{"at":"2026-12-16T02:05:00+00:00","bus":"Bus 12","first_name":"Aarav"}`,
			recent, "बस में सवार", "Aarav 7:35 AM बजे Bus 12 में सवार हुए (देर से मिली सूचना)"},
		{"gu late", "approaching", "gu", approach, now.Add(-30 * time.Minute), "બસ નજીક છે",
			"Bus 12, Maple Street થી લગભગ 5 મિનિટ દૂર છે (મોડી માહિતી)"},
		{"exactly 10 min: not late", "delay", "en", delay, now.Add(-10 * time.Minute), "STORED", "stored body"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			title, body := RenderPush(c.event, c.lang, "STORED", "stored body", []byte(c.data), c.created, now)
			if title != c.title || body != c.body {
				t.Fatalf("got %q / %q\nwant %q / %q", title, body, c.title, c.body)
			}
		})
	}
}

// TestPushData: only the deep link's screen and ids reach the device (docs/07 §3), with the event and row id.
func TestPushData(t *testing.T) {
	d := pushData("boarded", 42, []byte(`{"screen":"child","student_id":7,"trip_id":4,"boarding_id":9,`+
		`"first_name":"Aarav","bus":"Bus 12","stop":"Maple","at":"2026-12-16T02:12:00Z","alert_id":null}`))
	want := map[string]string{"event": "boarded", "notification_id": "42", "screen": "child", "student_id": "7",
		"trip_id": "4"}
	if len(d) != len(want) {
		t.Fatalf("data %v", d)
	}
	for k, v := range want {
		if d[k] != v {
			t.Fatalf("data[%s] = %q, want %q (%v)", k, d[k], v, d)
		}
	}
	for _, v := range d {
		if strings.Contains(v, "Aarav") {
			t.Fatal("a name reached the data payload")
		}
	}
	if d := pushData("alert", 1, []byte(`{`)); len(d) != 2 {
		t.Fatalf("bad JSON data %v", d)
	}
	if ch, urgent := pushChannel("sos"); ch != pushChannelSOS || !urgent {
		t.Fatal("sos channel")
	}
	if ch, urgent := pushChannel("alert"); ch != pushChannelAlerts || urgent {
		t.Fatal("alert channel")
	}
	if ch, _ := pushChannel("boarded"); ch != pushChannelTrip {
		t.Fatal("trip channel")
	}
}

func TestPushRetryDelay(t *testing.T) {
	want := []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	for n, w := range want {
		if got := pushRetryDelay(int16(n)); got != w {
			t.Fatalf("after %d failures: %v, want %v", n, got, w)
		}
	}
}
