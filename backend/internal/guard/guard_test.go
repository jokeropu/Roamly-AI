package guard

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"  5 days\nin Rome ":                   "5 days\nin Rome",
		"Ro\u200bme\u202e\U000E0041":           "Rome",
		"\u0995\u09cd\u200d\u09b7":             "\u0995\u09cd\u200d\u09b7",
		"\u200b\u2060":                         "",
		"caf\u00e9 \U0001F469\u200d\U0001F373": "caf\u00e9 \U0001F469\u200d\U0001F373",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrivate(t *testing.T) {
	for in, want := range map[string]bool{
		"pay with 4242 4242 4242 4242":              true,
		"card 4242-4242-4242-4242.":                 true,
		"mail me at someone@example.com":            true,
		"4242 4242 4242 4241 is not a card":         false,
		"3 days in Tokyo from 2027-03-05 for $1200": false,
		"2027-03-05 2027-03-12 2027-03-19":          false,
		"meet @ 5.30 pm":                            false,
	} {
		if got := Private(in); got != want {
			t.Errorf("Private(%q) = %v, want %v", in, got, want)
		}
	}
}
