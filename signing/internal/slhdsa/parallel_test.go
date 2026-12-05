package slhdsa

import (
	"bytes"
	"math/rand/v2"
	"runtime"
	"testing"
)

// The parallel signature is upstream's sequential one, byte for byte, for keys, messages and
// randomizers of every kind the network signs with and more: empty, short and long messages, the
// deterministic randomizer and random ones. TestACVPSigGen checks both against NIST's signatures too.
func TestParallelSigningIsSequentialSigning(t *testing.T) {
	random := rand.NewChaCha8([32]byte{'p', 'a', 'r', 'a', 'l', 'l', 'e', 'l'})
	for i := range 4 {
		_, key, err := GenerateKey(random, SHAKE_128f)
		if err != nil {
			t.Fatal(err)
		}
		for _, size := range []int{0, 1 + i, 4096 + 61*i} {
			message := make([]byte, size)
			_, _ = random.Read(message)
			addRand := key.publicKey.seed
			if size > 0 {
				addRand = make([]byte, len(key.publicKey.seed))
				_, _ = random.Read(addRand)
			}
			sequential, err := slhSignInternal(&key, message, addRand)
			if err != nil {
				t.Fatal(err)
			}
			parallel, err := slhSignInternalParallel(&key, message, addRand)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(parallel, sequential) {
				t.Errorf("key %d, a message of %d bytes: the parallel signature differs from the sequential one", i, size)
			}
		}
	}
}

// With one thread, the goroutines take turns, and the signature is the same.
func TestParallelSigningOnOneThread(t *testing.T) {
	_, key, err := GenerateKey(rand.NewChaCha8([32]byte{'o', 'n', 'e'}), SHAKE_128f)
	if err != nil {
		t.Fatal(err)
	}
	message := []byte("one thread")
	sequential, err := slhSignInternal(&key, message, key.publicKey.seed)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	parallel, err := slhSignInternalParallel(&key, message, key.publicKey.seed)
	if err != nil || !bytes.Equal(parallel, sequential) {
		t.Errorf("on one thread, the parallel signature differs from the sequential one (%v)", err)
	}
}

func benchmarkSigning(b *testing.B, sign func(*PrivateKey, []byte, []byte) ([]byte, error)) {
	_, key, err := GenerateKey(rand.NewChaCha8([32]byte{'b', 'e', 'n', 'c', 'h'}), SHAKE_128f)
	if err != nil {
		b.Fatal(err)
	}
	message := make([]byte, 128)
	for b.Loop() {
		message[0]++
		if _, err := sign(&key, message, key.publicKey.seed); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSignSequential(b *testing.B) { benchmarkSigning(b, slhSignInternal) }
func BenchmarkSignParallel(b *testing.B)   { benchmarkSigning(b, slhSignInternalParallel) }
