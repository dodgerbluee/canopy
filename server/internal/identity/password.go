// Package identity owns owner credentials and server-side sessions:
// Argon2id password envelopes, opaque session tokens (stored hashed),
// CSRF protection, session expiry, revocation, and login rate limiting.
package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	// MaxPasswordLen bounds hashing work per request (DoS guard).
	MaxPasswordLen = 1024
	keyLen         = 32
	saltLen        = 16
)

// ErrMalformedHash marks an encoded hash that cannot be parsed; callers
// treat it as a verification failure, never as a retryable error.
var ErrMalformedHash = errors.New("malformed password hash")

// Argon2Params are persisted inside every hash, so verification never
// depends on current defaults; raising defaults later only affects new
// hashes (rehash-on-login is a later optimization, not a correctness
// requirement).
type Argon2Params struct {
	Memory      uint32 // KiB
	Iterations  uint32
	Parallelism uint8
}

// ProductionParams is the RFC 9106 second recommended option tuned for a
// single-owner host: 64 MiB, 3 iterations, parallelism 2.
var ProductionParams = Argon2Params{Memory: 65536, Iterations: 3, Parallelism: 2}

// cheapParams bounds decode work for hashes we did not create; anything
// larger is rejected before argon2 runs.
var cheapParams = Argon2Params{Memory: 1 << 22, Iterations: 1 << 16, Parallelism: 64}

// Each hash holds 64 MiB while it runs, so only a few run at once, a short queue
// waits its turn and the rest are refused. The limits are for the whole process,
// whoever is asking.
const (
	maxHashing = 3
	maxWaiting = 20
)

var (
	hashing     = make(chan struct{}, maxHashing)
	waiting     atomic.Int32
	hashingWait = 10 * time.Second
)

// ErrBusy means the password was neither checked nor stored: too many others
// were waiting.
var ErrBusy = errors.New("too many people are signing in; try again in a moment")

// deriveKey is the only caller of argon2.
func deriveKey(ctx context.Context, password string, salt []byte, p Argon2Params, size uint32) ([]byte, error) {
	if err := takeTurn(ctx); err != nil {
		return nil, err
	}
	defer func() {
		// Go would let the next hash start before it frees this one's 64 MiB, and
		// a burst of sign-ins would need far more memory than three hashes.
		runtime.GC()
		<-hashing
	}()
	return argon2.IDKey([]byte(password), salt, p.Iterations, p.Memory, p.Parallelism, size), nil
}

// takeTurn returns once this caller may hash. The caller gives the turn back.
func takeTurn(ctx context.Context) error {
	select {
	case hashing <- struct{}{}:
		return nil
	default:
	}
	// Counted before it is compared, so a burst cannot slip past together.
	defer waiting.Add(-1)
	if waiting.Add(1) > maxWaiting {
		return ErrBusy
	}
	ctx, cancel := context.WithTimeout(ctx, hashingWait)
	defer cancel()
	select {
	case hashing <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ErrBusy
	}
}

type PasswordHasher struct {
	Params Argon2Params
	rnd    io.Reader
}

func NewPasswordHasher(p Argon2Params) *PasswordHasher {
	return &PasswordHasher{Params: p, rnd: rand.Reader}
}

// Hash produces $argon2id$v=19$m=,t=,p=$salt$hash (RawStd base64).
func (h *PasswordHasher) Hash(ctx context.Context, password string) (string, error) {
	if password == "" || len(password) > MaxPasswordLen {
		return "", errors.New("password must be non-empty and at most 1024 bytes")
	}
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(h.rnd, salt); err != nil {
		return "", fmt.Errorf("salt: %w", err)
	}
	key, err := deriveKey(ctx, password, salt, h.Params, keyLen)
	if err != nil {
		return "", err
	}
	return encodeHash(h.Params, salt, key), nil
}

// Decoy is a hash no password matches. Checking against it costs as much as
// checking a real one.
func (h *PasswordHasher) Decoy() string {
	random := make([]byte, saltLen+keyLen)
	_, _ = rand.Read(random)
	return encodeHash(h.Params, random[:saltLen], random[saltLen:])
}

func encodeHash(p Argon2Params, salt, key []byte) string {
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		p.Memory, p.Iterations, p.Parallelism,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	)
}

// VerifyPassword decodes the stored parameters and compares the derived
// key in constant time. A wrong password and a malformed hash are both
// ErrInvalidCredential; ErrBusy means nothing was compared.
func VerifyPassword(ctx context.Context, encoded, password string) error {
	if password == "" || len(password) > MaxPasswordLen {
		return ErrInvalidCredential
	}
	p, salt, key, err := decodeHash(encoded)
	if err != nil {
		return ErrInvalidCredential
	}
	got, err := deriveKey(ctx, password, salt, p, uint32(len(key)))
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(key, got) != 1 {
		return ErrInvalidCredential
	}
	return nil
}

func decodeHash(s string) (Argon2Params, []byte, []byte, error) {
	parts := strings.Split(s, "$")
	// leading empty field from the initial '$'
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return Argon2Params{}, nil, nil, ErrMalformedHash
	}
	var p Argon2Params
	for _, kv := range strings.Split(parts[3], ",") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return Argon2Params{}, nil, nil, ErrMalformedHash
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return Argon2Params{}, nil, nil, ErrMalformedHash
		}
		switch k {
		case "m":
			p.Memory = uint32(n)
		case "t":
			p.Iterations = uint32(n)
		case "p":
			p.Parallelism = uint8(n)
		default:
			return Argon2Params{}, nil, nil, ErrMalformedHash
		}
	}
	if p.Memory == 0 || p.Iterations == 0 || p.Parallelism == 0 ||
		p.Memory > cheapParams.Memory || p.Iterations > cheapParams.Iterations ||
		p.Parallelism > cheapParams.Parallelism {
		return Argon2Params{}, nil, nil, ErrMalformedHash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < saltLen {
		return Argon2Params{}, nil, nil, ErrMalformedHash
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(key) < 16 {
		return Argon2Params{}, nil, nil, ErrMalformedHash
	}
	return p, salt, key, nil
}
