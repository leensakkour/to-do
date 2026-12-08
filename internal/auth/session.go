package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

// SessionCookieName is the cookie that carries the login token.
const SessionCookieName = "todo_session"

// NewSessionToken returns a cryptographically random 256-bit token,
// URL-safe base64 encoded (43 chars).
//
// WHY crypto/rand, not math/rand?  math/rand is PREDICTABLE — if an attacker
// learns one output they can reconstruct every other "random" session and
// impersonate your users. crypto/rand draws from the OS entropy pool and is
// the only acceptable source for security material.
func NewSessionToken() (string, error) {
	buf := make([]byte, 32) // 32 bytes = 256 bits of entropy
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashToken applies SHA-256 to the raw cookie value.
//
// Why hash a token we just made random?  Because the DATABASE now contains
// something an attacker with a DB dump cannot reverse into a working cookie.
// (base64 of 32 random bytes is already infeasible to brute force, but
// defense in depth is the norm — same reasoning as hashing passwords.)
func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
