package auth

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func key() []byte { return []byte("0123456789abcdef0123456789abcdef") }

func newSigner(t *testing.T) *Signer {
	t.Helper()
	signer, err := NewSigner("ch_uid", key(), time.Hour)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	return signer
}

func TestSignAndVerify(t *testing.T) {
	signer := newSigner(t)
	value := signer.Sign("u-1")
	userID, err := signer.Verify(value)
	if err != nil || userID != "u-1" {
		t.Fatalf("verify = %q, %v", userID, err)
	}
	if _, err := signer.Verify(value + "x"); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("tampered value accepted: %v", err)
	}
	other, err := NewSigner("ch_uid", []byte("ffffffffffffffffffffffffffffffff"), time.Hour)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	if _, err := other.Verify(value); !errors.Is(err, ErrBadSignature) {
		t.Fatalf("foreign key accepted: %v", err)
	}
}

func TestReadTellsMissingFromForged(t *testing.T) {
	signer := newSigner(t)
	request := httptest.NewRequest("GET", "/api/x", nil)
	if _, present, err := signer.Read(request); present || err != nil {
		t.Fatalf("empty request read as present=%v err=%v", present, err)
	}
	request = httptest.NewRequest("GET", "/api/x", nil)
	request.Header.Set("Cookie", "ch_uid=forged.value")
	if _, present, err := signer.Read(request); !present || !errors.Is(err, ErrBadSignature) {
		t.Fatalf("forged cookie read as present=%v err=%v", present, err)
	}
	request = httptest.NewRequest("GET", "/api/x", nil)
	request.Header.Set("Cookie", "ch_uid="+signer.Sign("u-2"))
	if userID, present, err := signer.Read(request); !present || err != nil || userID != "u-2" {
		t.Fatalf("valid cookie read as %q present=%v err=%v", userID, present, err)
	}
}

func TestNewSignerValidatesConfig(t *testing.T) {
	cases := map[string]struct {
		name string
		key  []byte
		ttl  time.Duration
	}{
		"no name":  {key: key(), ttl: time.Hour},
		"short":    {name: "ch_uid", key: []byte("short"), ttl: time.Hour},
		"no ttl":   {name: "ch_uid", key: key()},
		"negative": {name: "ch_uid", key: key(), ttl: -time.Hour},
	}
	for label, testCase := range cases {
		if _, err := NewSigner(testCase.name, testCase.key, testCase.ttl); err == nil {
			t.Fatalf("%s: config accepted", label)
		}
	}
}

func TestSetCookieIsHttpOnly(t *testing.T) {
	signer := newSigner(t)
	recorder := httptest.NewRecorder()
	signer.Set(recorder, "u-1")
	header := recorder.Header().Get("Set-Cookie")
	for _, want := range []string{"HttpOnly", "Path=/", "SameSite=Lax"} {
		if !strings.Contains(header, want) {
			t.Fatalf("cookie %q misses %s", header, want)
		}
	}
}
