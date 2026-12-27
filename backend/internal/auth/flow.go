package auth

import "strings"

// splitFlow reads the sign-in cookie. None of its three parts can contain a full stop
// except the PKCE verifier, which comes last.
func splitFlow(v string) (state, nonce, verifier string, ok bool) {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}
