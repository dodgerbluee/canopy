package identity

import (
	"context"
	"errors"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// cheap test params; production calibration is exercised via the decode
// path (params travel inside the hash).
var testParams = Argon2Params{Memory: 64, Iterations: 1, Parallelism: 1}

func TestHashVerifyRoundTrip(t *testing.T) {
	h := NewPasswordHasher(testParams)
	enc, err := h.Hash(context.Background(), "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("unexpected envelope: %s", enc)
	}
	if err := VerifyPassword(context.Background(), enc, "correct horse battery staple"); err != nil {
		t.Fatal("valid password rejected")
	}
	if err := VerifyPassword(context.Background(), enc, "wrong password"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatal("wrong password accepted")
	}
}

func TestParamsStoredAlongsideHash(t *testing.T) {
	// a hash created with one calibration must still verify after the
	// production defaults move on
	h := NewPasswordHasher(Argon2Params{Memory: 128, Iterations: 2, Parallelism: 1})
	enc, err := h.Hash(context.Background(), "pw")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(enc, "m=128,t=2,p=1") {
		t.Fatalf("params not embedded: %s", enc)
	}
	if err := VerifyPassword(context.Background(), enc, "pw"); err != nil {
		t.Fatal("verification must use embedded params, not current defaults")
	}
}

func TestSaltsDiffer(t *testing.T) {
	h := NewPasswordHasher(testParams)
	a, _ := h.Hash(context.Background(), "same")
	b, _ := h.Hash(context.Background(), "same")
	if a == b {
		t.Fatal("two hashes of the same password are identical — salt missing")
	}
}

func TestEmptyAndPasswordLimits(t *testing.T) {
	h := NewPasswordHasher(testParams)
	if _, err := h.Hash(context.Background(), ""); err == nil {
		t.Fatal("empty password accepted")
	}
	if _, err := h.Hash(context.Background(), strings.Repeat("x", MaxPasswordLen+1)); err == nil {
		t.Fatal("oversized password accepted")
	}
	enc, _ := h.Hash(context.Background(), "ok")
	if err := VerifyPassword(context.Background(), enc, ""); !errors.Is(err, ErrInvalidCredential) {
		t.Fatal("empty password verifies")
	}
}

func TestMalformedHashesRejected(t *testing.T) {
	h := NewPasswordHasher(testParams)
	good, _ := h.Hash(context.Background(), "pw")
	cases := []string{
		"",
		"plaintext",
		"$argon2i$v=19$m=64,t=1,p=1$AAAA$AAAA",  // wrong algorithm
		"$argon2id$v=16$m=64,t=1,p=1$AAAA$AAAA", // wrong version
		"$argon2id$v=19$m=64,t=1$AAAA$AAAA",     // missing param
		"$argon2id$v=19$m=64,t=1,p=1,x=9$AAAA$AAAA",    // unknown param
		"$argon2id$v=19$m=0,t=1,p=1$AAAA$AAAA",         // zero memory
		"$argon2id$v=19$m=999999999,t=1,p=1$AAAA$AAAA", // DoS-sized memory
		"$argon2id$v=19$m=64,t=1,p=1$not-base64!$AAAA", // bad salt
	}
	// tampered key must fail while the envelope stays parseable.
	// The last base64url char of a 43-char (32-byte) tag carries only
	// 4 data bits — its low 2 bits are ignored padding — so a naive
	// A->B flip can decode to identical bytes (latent flake). Toggle a
	// bit that is guaranteed to change the decoded tag instead.
	const b64url = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := good[len(good)-1]
	v := strings.IndexByte(b64url, last)
	if v < 0 {
		t.Fatalf("hash tail %q is not base64url", last)
	}
	flip := b64url[v^0b010000]
	tampered := good[:len(good)-1] + string(flip)
	cases = append(cases, tampered)
	for _, c := range cases {
		if err := VerifyPassword(context.Background(), c, "pw"); !errors.Is(err, ErrInvalidCredential) {
			t.Errorf("accepted malformed/tampered hash %q", c)
		}
	}
}

func TestOnlyAFewPasswordsAreHashedAtOnce(t *testing.T) {
	ctx, h := context.Background(), NewPasswordHasher(testParams)
	enc, err := h.Hash(ctx, "pw")
	if err != nil {
		t.Fatal(err)
	}
	for range maxHashing {
		hashing <- struct{}{}
	}
	wait := hashingWait
	hashingWait = 20 * time.Millisecond
	defer func() { hashingWait = wait }()
	if _, err := h.Hash(ctx, "pw"); !errors.Is(err, ErrBusy) {
		t.Fatalf("hashing past the limit: %v", err)
	}
	if err := VerifyPassword(ctx, enc, "pw"); !errors.Is(err, ErrBusy) {
		t.Fatalf("checking past the limit: %v", err)
	}
	if err := VerifyPassword(ctx, h.Decoy(), "pw"); !errors.Is(err, ErrBusy) {
		t.Fatalf("the decoy is outside the limit: %v", err)
	}
	hashingWait = time.Minute
	var group sync.WaitGroup
	var failed atomic.Int32
	for range 20 {
		group.Go(func() {
			if VerifyPassword(ctx, enc, "pw") != nil {
				failed.Add(1)
			}
		})
	}
	for range maxHashing {
		<-hashing
	}
	group.Wait()
	if failed.Load() != 0 || len(hashing) != 0 {
		t.Fatalf("%d waiting checks failed, %d turns not given back", failed.Load(), len(hashing))
	}
}

// However many ask at once, only a short queue waits and the rest hear so at once.
func TestOnlyAShortQueueWaitsToHash(t *testing.T) {
	ctx, h := context.Background(), NewPasswordHasher(testParams)
	for range maxHashing {
		hashing <- struct{}{}
	}
	var group sync.WaitGroup
	var busy, done atomic.Int32
	for range 80 {
		group.Go(func() {
			if _, err := h.Hash(ctx, "pw"); errors.Is(err, ErrBusy) {
				busy.Add(1)
			} else if err == nil {
				done.Add(1)
			}
		})
	}
	deadline := time.Now().Add(5 * time.Second)
	for busy.Load() < 80-maxWaiting && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	refused := busy.Load()
	for range maxHashing {
		<-hashing
	}
	group.Wait()
	if refused != 80-maxWaiting || done.Load() != maxWaiting || waiting.Load() != 0 {
		t.Fatalf("refused %d, hashed %d, still waiting %d", refused, done.Load(), waiting.Load())
	}
}

// Anyone may send these, so they must be refused without a password being hashed.
func TestPublicCallsAreRefusedBeforeHashing(t *testing.T) {
	s, _ := accountFixture(t)
	ctx := context.Background()
	for range maxHashing {
		hashing <- struct{}{}
	}
	wait := hashingWait
	hashingWait = time.Millisecond
	defer func() {
		hashingWait = wait
		for range maxHashing {
			<-hashing
		}
	}()
	in := SetupInput{Username: "stranger", Password: "stranger-passphrase", WorkspaceName: "Trees", Timezone: "UTC", Currency: "USD"}
	if _, _, err := s.Setup(ctx, in); !errors.Is(err, ErrOwnerExists) {
		t.Errorf("setup: %v", err)
	}
	token := strings.Repeat("x", 43)
	if _, _, err := s.RegisterExisting(ctx, token, in); !errors.Is(err, ErrHandover) {
		t.Errorf("handover: %v", err)
	}
	if _, _, err := s.AcceptInvite(ctx, token, UserInput{Username: "stranger", Password: in.Password}); !errors.Is(err, ErrInvite) {
		t.Errorf("invite: %v", err)
	}
}

func TestDecoyCostsTheSameAndMatchesNothing(t *testing.T) {
	h := NewPasswordHasher(ProductionParams)
	p, salt, key, err := decodeHash(h.Decoy())
	if err != nil || p != ProductionParams || len(salt) != saltLen || len(key) != keyLen {
		t.Fatalf("%+v %d %d %v", p, len(salt), len(key), err)
	}
	if h.Decoy() == h.Decoy() {
		t.Fatal("the decoy is predictable")
	}
}

// Go frees memory in its own time; a burst of sign-ins can't wait for that.
func TestAHashGivesItsMemoryBackBeforeTheNext(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	if _, err := NewPasswordHasher(ProductionParams).Hash(context.Background(), "made-up-password"); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if after.HeapAlloc > before.HeapAlloc+32<<20 {
		t.Fatalf("%d MiB still held after one hash", (after.HeapAlloc-before.HeapAlloc)>>20)
	}
}
