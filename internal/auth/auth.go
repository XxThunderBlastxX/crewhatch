// Package auth hashes passwords and makes the random secrets used for
// sessions, invites and runners.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// OWASP's recommended argon2id settings.
const (
	memory  = 19 * 1024
	passes  = 2
	threads = 1
)

// Hashing is meant to be slow, so only a few run at once. Without this, a burst
// of sign-ins could use up the server's memory.
var slots = make(chan struct{}, 8)

func HashPassword(password string) string {
	slots <- struct{}{}
	defer func() { <-slots }()
	salt := make([]byte, 16)
	rand.Read(salt)
	key := argon2.IDKey([]byte(password), salt, passes, memory, threads, 32)
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memory, passes, threads, b.EncodeToString(salt), b.EncodeToString(key))
}

func CheckPassword(password, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unknown password format")
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, err
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	slots <- struct{}{}
	defer func() { <-slots }()
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

var decoy = sync.OnceValue(func() string { return HashPassword("no such account") })

// Decoy takes as long as a real check, so timing doesn't reveal which emails
// have an account.
func Decoy(password string) { CheckPassword(password, decoy()) }

// NewToken returns a secret for the person and the hash to store.
func NewToken() (token string, hash []byte) {
	b := make([]byte, 32)
	rand.Read(b)
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, Hash(token)
}

func Hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// No 0, 1, I or O, because people type this code by hand.
const codeLetters = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// NewCode returns a short code such as K7QM-3XWP-9TRA for pairing a computer.
func NewCode() (code string, hash []byte) {
	b := make([]byte, 12)
	rand.Read(b)
	var s strings.Builder
	for i, v := range b {
		if i > 0 && i%4 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(codeLetters[int(v)%len(codeLetters)])
	}
	return s.String(), Hash(NormalCode(s.String()))
}

func NormalCode(code string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(codeLetters, r) {
			return r
		}
		return -1
	}, strings.ToUpper(code))
}

// Limiter allows a number of tries per key in each window.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	tries  map[string][]time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, tries: map[string][]time.Time{}}
}

func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.tries) > 10000 {
		for k, t := range l.tries {
			if now.Sub(t[len(t)-1]) > l.window {
				delete(l.tries, k)
			}
		}
	}
	recent := l.tries[key][:0]
	for _, t := range l.tries[key] {
		if now.Sub(t) < l.window {
			recent = append(recent, t)
		}
	}
	if len(recent) >= l.max {
		l.tries[key] = recent
		return false
	}
	l.tries[key] = append(recent, now)
	return true
}
