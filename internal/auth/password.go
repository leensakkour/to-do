// Package auth implements password hashing and login sessions.
package auth

import (
	"errors"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

// bcryptCost is the CPU cost parameter: 2^cost iterations.
// 12 ≈ 250ms per hash on modern hardware — slow ON PURPOSE.
//
// WHY SLOW?  Passwords are chosen by humans ("Summer2024!"), so an attacker
// with a stolen hash can try billions of guesses. bcrypt makes EACH guess
// cost 250ms instead of nanoseconds, and it also includes a random salt so
// identical passwords produce different hashes (defeats rainbow tables).
//
// SHA-256/MD5 are NOT suitable here: they are fast — exactly what an attacker
// wants. Never invent your own scheme; never store plaintext passwords.
const bcryptCost = 12

// HashPassword converts a plaintext password into a bcrypt hash suitable
// for storage. The hash embeds its own cost and salt (60 chars total).
func HashPassword(plaintext string) (string, error) {
	if len(plaintext) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(plaintext), bcryptCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

// CheckPassword compares plaintext against a stored bcrypt hash.
// It returns nil on success, an error on mismatch.
//
// Timing-safe by construction: bcrypt.CompareHashAndPassword compares
// internally without leaking how many characters matched.
func CheckPassword(storedHash, plaintext string) error {
	if err := bcrypt.CompareHashAndPassword([]byte(storedHash), []byte(plaintext)); err != nil {
		// Deliberately generic: never reveal "user doesn't exist" vs
		// "wrong password" — that leaks which emails are registered.
		return errors.New("invalid credentials")
	}
	return nil
}
