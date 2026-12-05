package signing

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"testing"

	"github.com/eval-apply-labs/go-ledger/signing/internal/slhdsa"
)

// The facts of SLH-DSA-SHAKE-128f, the composite's third component: its name and sizes, a private key
// stored as three seeds that derive its public key, deterministic signatures, and a key or a signature
// of any other size refused. Its signatures' correctness is the copy's, which NIST's vectors check
// (signing/internal/slhdsa/acvp_test.go).
func TestSLHDSAFacts(t *testing.T) {
	var scheme component = slhdsaShake128f{}
	if scheme.Name() != "SLH-DSA-SHAKE-128f" || scheme.PublicKeySize() != 32 || scheme.privateKeySize() != 48 || scheme.SignatureSize() != 17088 {
		t.Fatalf("%s: %d-byte public keys, %d-byte private keys, %d-byte signatures; want SLH-DSA-SHAKE-128f, 32, 48 and 17088",
			scheme.Name(), scheme.PublicKeySize(), scheme.privateKeySize(), scheme.SignatureSize())
	}
	publicKey, seeds, err := scheme.GenerateKey()
	if err != nil || len(publicKey) != 32 || len(seeds) != 48 {
		t.Fatalf("GenerateKey: a %d-byte public key and %d bytes of seeds (%v)", len(publicKey), len(seeds), err)
	}
	derivedPublic, _, err := slhdsa.NewKeyFromSeeds(slhdsa.SHAKE_128f, seeds[:16], seeds[16:32], seeds[32:])
	if err != nil || !bytes.Equal(derivedPublic.Bytes(), publicKey) || !bytes.Equal(publicKey[:16], seeds[32:]) {
		t.Fatalf("the seeds do not derive the public key, whose first half is PK.seed (%v)", err)
	}
	key, err := scheme.ParsePrivateKey(seeds)
	if err != nil || !bytes.Equal(key.PublicKey(), publicKey) {
		t.Fatalf("the seeds do not parse back to the public key (%v)", err)
	}
	message := []byte("pay 1.00 to bakery")
	first, err := key.Sign(message)
	second, _ := key.Sign(message)
	if err != nil || len(first) != 17088 || !bytes.Equal(first, second) || !scheme.Verify(publicKey, message, first) {
		t.Fatalf("a %d-byte signature, deterministic %v, verifying %v (%v)", len(first), bytes.Equal(first, second), scheme.Verify(publicKey, message, first), err)
	}
	if scheme.Verify(publicKey, []byte("pay 1000000.00 to mallory"), first) {
		t.Fatal("the signature verified for another message")
	}
	for _, size := range []int{0, 16, 31, 33, 64} {
		if err := scheme.ValidatePublicKey(make([]byte, size)); err == nil || err.Error() != fmt.Sprintf("a public key is 32 bytes, not %d", size) {
			t.Errorf("a %d-byte key: %v", size, err)
		}
		if scheme.Verify(make([]byte, size), message, first) {
			t.Errorf("a %d-byte key verified", size)
		}
	}
	for _, size := range []int{0, 7856, 17087, 17089} {
		if scheme.Verify(publicKey, message, make([]byte, size)) {
			t.Errorf("a %d-byte signature verified", size)
		}
	}
	for _, size := range []int{0, 32, 47, 49, 64} {
		if _, err := scheme.ParsePrivateKey(make([]byte, size)); err == nil {
			t.Errorf("a %d-byte private key was parsed", size)
		}
	}
}

// Every 32 bytes are an SLH-DSA key, in one encoding, and none is weak: ValidatePublicKey takes random
// ones, and no signature made under one key verifies under another.
func TestSLHDSAValidatePublicKeyTakesEveryKeyOfItsSize(t *testing.T) {
	scheme := slhdsaShake128f{}
	publicKey, seeds, _ := scheme.GenerateKey()
	key, _ := scheme.ParsePrivateKey(seeds)
	signature, _ := key.Sign([]byte("x"))
	for range 100 {
		other := make([]byte, 32)
		rand.Read(other)
		if err := scheme.ValidatePublicKey(other); err != nil {
			t.Fatalf("the key %x was refused: %v", other, err)
		}
		if !bytes.Equal(other, publicKey) && scheme.Verify(other, []byte("x"), signature) {
			t.Fatalf("a signature verified under another key, %x", other)
		}
	}
}
