package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func TestPasswordRoundTrip(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("unexpected hash format: %s", hash)
	}

	ok, err := VerifyPassword("correct horse battery staple", hash)
	if err != nil || !ok {
		t.Errorf("VerifyPassword(right password) = %v, %v; want true, nil", ok, err)
	}
	ok, err = VerifyPassword("wrong", hash)
	if err != nil || ok {
		t.Errorf("VerifyPassword(wrong password) = %v, %v; want false, nil", ok, err)
	}

	other, _ := HashPassword("correct horse battery staple")
	if other == hash {
		t.Error("two hashes of the same password are equal: the salt is not random")
	}
}

func TestVerifyPasswordRejectsMalformedHashes(t *testing.T) {
	for _, hash := range []string{
		"",
		"plain text",
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$a2V5",
		"$argon2id$v=18$m=19456,t=2,p=1$c2FsdHNhbHQ$a2V5",
		"$argon2id$v=19$m=0,t=2,p=1$c2FsdHNhbHQ$a2V5",
		"$argon2id$v=19$m=19456,t=2,p=1$not base64!$a2V5",
		"$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$",
		"$argon2id$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ",
	} {
		if ok, err := VerifyPassword("x", hash); ok || err != ErrInvalidHash {
			t.Errorf("VerifyPassword(%q) = %v, %v; want false, ErrInvalidHash", hash, ok, err)
		}
	}
}

var testSecret = []byte("0123456789abcdef0123456789abcdef")

func TestTokenRoundTrip(t *testing.T) {
	tokens, err := NewTokens(testSecret, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []User{
		{ID: "u1", Name: "Ada"},
		{ID: "u2", Name: "Guest", Guest: true},
	} {
		token, err := tokens.Issue(want)
		if err != nil {
			t.Fatal(err)
		}
		got, err := tokens.Parse(token)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("Parse(Issue(%v)) = %v", want, got)
		}
	}
}

func TestTokenExpires(t *testing.T) {
	tokens, _ := NewTokens(testSecret, time.Hour)
	now := time.Now()
	tokens.now = func() time.Time { return now }
	token, _ := tokens.Issue(User{ID: "u1", Name: "Ada"})

	tokens.now = func() time.Time { return now.Add(59 * time.Minute) }
	if _, err := tokens.Parse(token); err != nil {
		t.Errorf("token rejected before it expires: %v", err)
	}
	tokens.now = func() time.Time { return now.Add(61 * time.Minute) }
	if _, err := tokens.Parse(token); err == nil {
		t.Error("expired token accepted")
	}
}

func TestTokenRejectsForgeries(t *testing.T) {
	tokens, _ := NewTokens(testSecret, time.Hour)
	other, _ := NewTokens([]byte("another secret, also 32 bytes long"), time.Hour)
	forged, _ := other.Issue(User{ID: "u1", Name: "Ada"})

	claims := jwt.MapClaims{"sub": "u1", "name": "Ada", "exp": time.Now().Add(time.Hour).Unix()}
	none, _ := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	noExpiry, _ := jwt.NewWithClaims(jwt.SigningMethodHS256,
		jwt.MapClaims{"sub": "u1", "name": "Ada"}).SignedString(testSecret)
	hs512, _ := jwt.NewWithClaims(jwt.SigningMethodHS512, claims).SignedString(testSecret)

	for name, token := range map[string]string{
		"other secret": forged,
		"alg none":     none,
		"no expiry":    noExpiry,
		"HS512":        hs512,
		"garbage":      "not.a.token",
	} {
		if _, err := tokens.Parse(token); err == nil {
			t.Errorf("%s: token accepted", name)
		}
	}
}

func TestNewTokensRejectsShortSecret(t *testing.T) {
	if _, err := NewTokens([]byte("too short"), time.Hour); err == nil {
		t.Error("short secret accepted")
	}
}
