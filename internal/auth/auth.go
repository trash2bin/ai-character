// Подписанная cookie идентичности: идентификатор пользователя и HMAC-SHA256,
// поэтому браузер не может выдать себя за другого.
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"
)

// подпись не совпала: значение изменено или подписано чужим ключом.
var ErrBadSignature = errors.New("cookie signature is invalid")

const minKeyBytes = 32

type Signer struct {
	name string
	key  []byte
	ttl  time.Duration
}

func NewSigner(name string, key []byte, ttl time.Duration) (*Signer, error) {
	if name == "" {
		return nil, errors.New("cookie name is required")
	}
	if len(key) < minKeyBytes {
		return nil, errors.New("cookie key must be at least 32 bytes")
	}
	if ttl <= 0 {
		return nil, errors.New("cookie ttl must be positive")
	}
	return &Signer{name: name, key: append([]byte(nil), key...), ttl: ttl}, nil
}

// выдаёт идентификатор нового пользователя.
func NewUserID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *Signer) Sign(userID string) string {
	return userID + "." + s.mac(userID)
}

// возвращает идентификатор из значения cookie или ErrBadSignature.
func (s *Signer) Verify(value string) (string, error) {
	userID, signature, found := strings.Cut(value, ".")
	if !found || userID == "" {
		return "", ErrBadSignature
	}
	if !hmac.Equal([]byte(signature), []byte(s.mac(userID))) {
		return "", ErrBadSignature
	}
	return userID, nil
}

// отличает отсутствие cookie от подделки: первое значит «новый пользователь».
func (s *Signer) Read(r *http.Request) (string, bool, error) {
	cookie, err := r.Cookie(s.name)
	if errors.Is(err, http.ErrNoCookie) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	userID, err := s.Verify(cookie.Value)
	if err != nil {
		return "", true, err
	}
	return userID, true, nil
}

// гасит cookie: с недействительной подписью клиент не должен застрять в 401.
func (s *Signer) Clear(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:   s.name,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
}

func (s *Signer) Set(w http.ResponseWriter, userID string) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.name,
		Value:    s.Sign(userID),
		Path:     "/",
		MaxAge:   int(s.ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Signer) mac(userID string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(userID))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
