// Package auth holds the authenticated user, password hashing and session
// tokens.
package auth

// User is an authenticated chat user. Guests have no account in the database:
// they only exist for as long as their session token is valid.
type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Guest bool   `json:"guest,omitempty"`
}
