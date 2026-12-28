package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// The memory, passes and threads that OWASP advises for Argon2id.
const (
	argonMemory  = 19 * 1024 // KiB
	argonTime    = 2
	argonThreads = 1

	MinPassword = 10
	maxPassword = 128
)

// slots limits how many passwords are worked on at once, because each one takes 19 MB of memory.
var slots = make(chan struct{}, 2)

func derive(password string, salt []byte, memory, time uint32, threads uint8, size uint32) []byte {
	slots <- struct{}{}
	defer func() { <-slots }()
	return argon2.IDKey([]byte(password), salt, time, memory, threads, size)
}

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key := derive(password, salt, argonMemory, argonTime, argonThreads, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key))
}

// nobody is checked when an email has no account, so that the answer takes as long as for one that has.
var nobody = HashPassword(Token())

// CheckPassword reports whether the password fits the hash. An empty hash never fits.
func CheckPassword(hash, password string) bool {
	known := hash != ""
	if !known {
		hash = nobody
	}
	var version int
	var memory, time uint32
	var threads uint8
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || utf8.RuneCountInString(password) > maxPassword {
		return false
	}
	if _, err := fmt.Sscanf(parts[2]+" "+parts[3], "v=%d m=%d,t=%d,p=%d", &version, &memory, &time, &threads); err != nil || version != argon2.Version {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := derive(password, salt, memory, time, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1 && known
}

// common holds the start of passwords that are guessed first.
var common = []string{"password", "passw0rd", "p@ssword", "p@ssw0rd", "qwerty", "123456", "1234567890", "iloveyou", "letmein", "welcome", "abc123", "admin", "roamly"}

// WeakPassword says what is wrong with a new password, or returns an empty string.
func WeakPassword(password, email string) string {
	n := utf8.RuneCountInString(password)
	if n < MinPassword {
		return fmt.Sprintf("Use at least %d characters for the password.", MinPassword)
	}
	if n > maxPassword {
		return fmt.Sprintf("Use at most %d characters for the password.", maxPassword)
	}
	low := strings.ToLower(password)
	distinct := map[rune]bool{}
	for _, r := range low {
		distinct[r] = true
	}
	// What is left after a common start has to be long enough to matter.
	for _, c := range common {
		if rest, ok := strings.CutPrefix(low, c); ok && len(rest) < 6 {
			return "This password is easy to guess. Try three or four unrelated words."
		}
	}
	if len(distinct) < 5 {
		return "This password is easy to guess. Try three or four unrelated words."
	}
	if name, _, _ := strings.Cut(strings.ToLower(email), "@"); len(name) >= 4 && strings.Contains(low, name) {
		return "Leave your email address out of the password."
	}
	return ""
}
