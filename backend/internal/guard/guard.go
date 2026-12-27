// Package guard checks text that people type before it is saved or sent to a language model.
package guard

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	email  = regexp.MustCompile(`[^\s@]+@[^\s@]+\.[A-Za-z]{2,}`)
	date   = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`)
	digits = regexp.MustCompile(`\d(?:[ -]?\d){12,18}`)
)

// Clean removes invisible characters, which can hide instructions from a reader. It keeps new lines, tabs and
// the two joiners that Bangla, Hindi, Arabic and emoji need.
func Clean(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n', r == '\t', r == '\u200c', r == '\u200d':
			return r
		case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co):
			return -1
		}
		return r
	}, s))
}

// Private reports whether text holds an email address or a payment card number. Planning needs neither.
func Private(s string) bool {
	if email.MatchString(s) {
		return true
	}
	for _, m := range digits.FindAllString(date.ReplaceAllString(s, "/"), -1) {
		if luhn(m) {
			return true
		}
	}
	return false
}

// luhn is the check that every payment card number passes.
func luhn(s string) bool {
	sum, double := 0, false
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		n := int(s[i] - '0')
		if double {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum, double = sum+n, !double
	}
	return sum%10 == 0
}
