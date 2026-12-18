package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestUsers(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ada := User{ID: "id-1", Username: "Ada", Name: "Ada Lovelace", PasswordHash: "hash"}
	if err := s.CreateUser(ctx, ada); err != nil {
		t.Fatal(err)
	}

	got, err := s.UserByUsername(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	if got != ada {
		t.Errorf("UserByUsername = %+v, want %+v", got, ada)
	}

	err = s.CreateUser(ctx, User{ID: "id-2", Username: "ADA", Name: "x", PasswordHash: "x"})
	if !errors.Is(err, ErrUsernameTaken) {
		t.Errorf("duplicate username: err = %v, want ErrUsernameTaken", err)
	}

	if _, err := s.UserByUsername(ctx, "grace"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown username: err = %v, want ErrNotFound", err)
	}
}

func TestOpenKeepsData(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "test.db")

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateUser(ctx, User{ID: "id-1", Username: "ada", Name: "Ada", PasswordHash: "h"}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.UserByUsername(ctx, "ada"); err != nil {
		t.Errorf("user lost after reopening: %v", err)
	}
}
