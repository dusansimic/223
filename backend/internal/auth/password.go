package auth

import (
	"fmt"

	"github.com/alexedwards/argon2id"
)

// MinPasswordLength is the minimum accepted password length.
const MinPasswordLength = 10

// HashPassword returns an argon2id PHC string for password.
func HashPassword(password string) (string, error) {
	h, err := argon2id.CreateHash(password, argon2id.DefaultParams)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return h, nil
}

// VerifyPassword reports whether password matches the argon2id hash.
func VerifyPassword(password, hash string) bool {
	ok, err := argon2id.ComparePasswordAndHash(password, hash)
	return err == nil && ok
}

var dummyHash = func() string {
	h, err := argon2id.CreateHash("wasched-dummy-password", argon2id.DefaultParams)
	if err != nil {
		panic(err) //nolint:forbidigo // static init failure, never happens
	}
	return h
}()

// BurnPasswordVerify performs a verification against a dummy hash so that
// unknown users cost as much time as known users with a wrong password.
func BurnPasswordVerify(password string) { _ = VerifyPassword(password, dummyHash) }
