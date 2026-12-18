package server

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/jeroendk/go-vuejs-chat/internal/auth"
	"github.com/jeroendk/go-vuejs-chat/internal/store"
)

const (
	minPasswordLen = 8
	maxPasswordLen = 128
	maxNameLen     = 32
)

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]{3,32}$`)

// dummyHash is checked when a username does not exist, so a failed login
// takes as long either way and does not reveal which usernames exist.
var dummyHash = sync.OnceValue(func() string {
	h, err := auth.HashPassword("not a real password")
	if err != nil {
		panic(err)
	}
	return h
})

type userResponse struct {
	User auth.User `json:"user"`
}

func (s *server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Name     string `json:"name"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.writeRequestError(w, err)
		return
	}

	if !usernamePattern.MatchString(req.Username) {
		writeError(w, http.StatusBadRequest, "A username has 3 to 32 letters, digits, '.', '-' or '_'.")
		return
	}
	if n := utf8.RuneCountInString(req.Password); n < minPasswordLen || n > maxPasswordLen {
		writeError(w, http.StatusBadRequest, "A password has 8 to 128 characters.")
		return
	}
	if req.Name == "" {
		req.Name = req.Username
	}
	name, ok := cleanName(req.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "A name has 1 to 32 characters.")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeRequestError(w, err)
		return
	}
	user := auth.User{ID: uuid.NewString(), Name: name}
	err = s.Users.CreateUser(r.Context(), store.User{
		ID:           user.ID,
		Username:     req.Username,
		Name:         user.Name,
		PasswordHash: hash,
	})
	if errors.Is(err, store.ErrUsernameTaken) {
		writeError(w, http.StatusConflict, "That username is taken.")
		return
	}
	if err != nil {
		s.writeRequestError(w, err)
		return
	}

	if err := s.startSession(w, user); err != nil {
		s.writeRequestError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, userResponse{user})
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.writeRequestError(w, err)
		return
	}
	if len(req.Password) > 4*maxPasswordLen {
		writeError(w, http.StatusUnauthorized, "Wrong username or password.")
		return
	}

	account, err := s.Users.UserByUsername(r.Context(), req.Username)
	if errors.Is(err, store.ErrNotFound) {
		_, _ = auth.VerifyPassword(req.Password, dummyHash())
		writeError(w, http.StatusUnauthorized, "Wrong username or password.")
		return
	}
	if err != nil {
		s.writeRequestError(w, err)
		return
	}
	ok, err := auth.VerifyPassword(req.Password, account.PasswordHash)
	if err != nil {
		s.writeRequestError(w, err)
		return
	}
	if !ok {
		writeError(w, http.StatusUnauthorized, "Wrong username or password.")
		return
	}

	user := auth.User{ID: account.ID, Name: account.Name}
	if err := s.startSession(w, user); err != nil {
		s.writeRequestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, userResponse{user})
}

func (s *server) handleGuest(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		s.writeRequestError(w, err)
		return
	}
	name, ok := cleanName(req.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "A name has 1 to 32 characters.")
		return
	}

	user := auth.User{ID: uuid.NewString(), Name: name, Guest: true}
	if err := s.startSession(w, user); err != nil {
		s.writeRequestError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, userResponse{user})
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.endSession(w)
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, ok := s.sessionUser(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "Not logged in.")
		return
	}
	writeJSON(w, http.StatusOK, userResponse{user})
}

// cleanName trims a display name, collapses its whitespace and reports
// whether it is valid: 1 to 32 characters, none of them control characters.
func cleanName(name string) (string, bool) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" || utf8.RuneCountInString(name) > maxNameLen {
		return "", false
	}
	for _, r := range name {
		if unicode.IsControl(r) || !unicode.IsPrint(r) {
			return "", false
		}
	}
	return name, true
}
