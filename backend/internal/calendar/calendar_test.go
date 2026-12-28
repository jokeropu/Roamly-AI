package calendar

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestBuild(t *testing.T) {
	raw := `{"title":"2 days in Tokyo","sample":true,
	"flight":{"id":"fl_1","airline":"Jet","numbers":"J 1","from":"DAC","to":"HND","depart_at":"2027-03-05 23:10","arrive_at":"2027-03-06 07:30","round_trip":true},
	"hotel":{"name":"Inn; East, Wing","address":"1 Road","check_in":"2027-03-05","check_out":"2027-03-07"},
	"days":[{"date":"2027-03-05","items":[
		{"start":"23:10","end":"07:30","title":"Fly","option_id":"fl_1"},
		{"start":"22:00","end":"01:00","title":"টোকিও শহরের রাতের বাজারে বন্ধুদের সঙ্গে খাওয়া এবং ঘোরাঘুরি","note":"Line one\nLine two","place":{"address":"2 Road"}},
		{"start":"late","end":"later","title":"Unreadable"}]},{"date":"2027-03-06","items":[]}]}`
	out, err := Build("id", json.RawMessage(raw), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSuffix(string(out), "\r\n"), "\r\n") {
		if len(l) > 75 || !utf8.ValidString(l) || strings.ContainsAny(l, "\r\n") {
			t.Errorf("bad line (%d bytes): %q", len(l), l)
		}
	}
	s := strings.ReplaceAll(string(out), "\r\n ", "")
	for _, want := range []string{
		"DTSTART:20270305T231000\r\nDTEND:20270306T073000\r\nSUMMARY:Flight DAC to HND",
		"DTSTART;VALUE=DATE:20270306\r\nDTEND;VALUE=DATE:20270307\r\nSUMMARY:Flight home\\, HND to DAC",
		"DTSTART;VALUE=DATE:20270305\r\nDTEND;VALUE=DATE:20270307\r\nSUMMARY:Stay at Inn\\; East\\, Wing",
		"DTSTART:20270305T220000\r\nDTEND:20270306T010000\r\nSUMMARY:টোকিও শহরের রাতের বাজারে বন্ধুদের সঙ্গে খাওয়া এবং ঘোরাঘুরি",
		`DESCRIPTION:Line one\nLine two\nSample data. Do not book from it.`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if n := strings.Count(s, "BEGIN:VEVENT"); n != 4 {
		t.Errorf("%d events, want 4", n)
	}
}
