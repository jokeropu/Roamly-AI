package auth

import "testing"

func TestPasswords(t *testing.T) {
	h := HashPassword("tulip orbit canal")
	if !CheckPassword(h, "tulip orbit canal") || CheckPassword(h, "tulip orbit cana") || CheckPassword("", "") || CheckPassword("broken", "x") {
		t.Fatal("wrong answer for a password")
	}
	if h == HashPassword("tulip orbit canal") {
		t.Fatal("two hashes of one password are the same")
	}
	for p, ok := range map[string]bool{
		"short": false, "aaaaaaaaaaaa": false, "password123": false, "1234567890123": false, "soham.sinha99": false,
		"tulip orbit canal": true, "नमस्ते दुनिया घर": true, "password tulip orbit": true,
	} {
		if got := WeakPassword(p, "soham.sinha@x.test") == ""; got != ok {
			t.Errorf("%q accepted: %v, want %v", p, got, ok)
		}
	}
}
