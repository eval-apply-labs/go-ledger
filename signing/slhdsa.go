package signing

import (
	"crypto/rand"
	"fmt"
	"io"

	"github.com/eval-apply-labs/go-ledger/signing/internal/slhdsa"
)

// slhdsaShake128f is SLH-DSA-SHAKE-128f (FIPS 205, NIST security level 1): the third component of the
// network's composite scheme (composite.go, network.go), never a scheme of its own on the network. Its
// security rests on SHAKE256 alone, a hash, and so on nothing the ledger does not already trust: the
// ledger's block hashes and state digests are hashes too. And its code is not Go's: it is the copy of
// circl's SLH-DSA and Keccak in signing/internal (README.md there), which uses nothing from Go's crypto
// packages, so a flaw in those, where ML-DSA-65 and Ed25519 both live, does not reach it.
//
// A public key is 32 bytes (PK.seed, PK.root), a signature 17088. A private key is stored as its three
// 16-byte seeds (SK.seed, SK.prf, PK.seed), 48 bytes, from which ParsePrivateKey derives PK.root, as
// ML-DSA-65 keeps its seed. Signing is deterministic (FIPS 205's randomizer is PK.seed), with an empty
// context: the composite's label separates its signatures from any other use of the key. Signing is
// slow, about 70 ms; FIPS 205's small variants, with signatures half as long, take a second or more,
// too slow for a validator's votes.
type slhdsaShake128f struct{} // implements component

var _ component = slhdsaShake128f{} // the compiler checks that slhdsaShake128f implements component

// slhdsaParameters is the parameter set the network uses.
const slhdsaParameters = slhdsa.SHAKE_128f

func (slhdsaShake128f) Name() string { return slhdsaParameters.String() }

func (slhdsaShake128f) SignatureSize() int { return slhdsaParameters.SignatureSize() }

func (slhdsaShake128f) PublicKeySize() int { return slhdsaParameters.PublicKeySize() }

func (slhdsaShake128f) privateKeySize() int { return 3 * slhdsaParameters.SeedSize() }

// ValidatePublicKey takes every key of the right size. Every 32 bytes are one SLH-DSA key, in one
// encoding, and none is weak: a forgery under any key needs a break of SHAKE256.
func (scheme slhdsaShake128f) ValidatePublicKey(publicKey []byte) error {
	if len(publicKey) != scheme.PublicKeySize() {
		return fmt.Errorf("a public key is %d bytes, not %d", scheme.PublicKeySize(), len(publicKey))
	}
	return nil
}

// GenerateKey draws the three seeds from crypto/rand and returns them with their public key. The
// randomness is the one thing it takes from Go's crypto packages, as every key the node makes does.
func (scheme slhdsaShake128f) GenerateKey() (publicKey, privateKey []byte, err error) {
	seeds := make([]byte, scheme.privateKeySize())
	if _, err := io.ReadFull(rand.Reader, seeds); err != nil {
		return nil, nil, err
	}
	key, err := scheme.ParsePrivateKey(seeds)
	if err != nil {
		return nil, nil, err
	}
	return key.PublicKey(), seeds, nil
}

// ParsePrivateKey derives the key from its three seeds, and refuses any other length.
func (scheme slhdsaShake128f) ParsePrivateKey(privateKey []byte) (PrivateKey, error) {
	if len(privateKey) != scheme.privateKeySize() {
		return nil, fmt.Errorf("a private key is %d bytes, not %d", scheme.privateKeySize(), len(privateKey))
	}
	seed := slhdsaParameters.SeedSize()
	public, private, err := slhdsa.NewKeyFromSeeds(slhdsaParameters, privateKey[:seed], privateKey[seed:2*seed], privateKey[2*seed:])
	if err != nil {
		return nil, err
	}
	return slhdsaKey{privateKey: private, publicKey: public.Bytes()}, nil
}

// Verify refuses a key or a signature of any size but the exact one, 32 and 17088 bytes, before any
// work, and never panics.
func (scheme slhdsaShake128f) Verify(publicKey, message, signature []byte) bool {
	if len(signature) != scheme.SignatureSize() || len(publicKey) != scheme.PublicKeySize() {
		return false
	}
	key, err := slhdsa.NewPublicKey(slhdsaParameters, publicKey)
	return err == nil && slhdsa.Verify(&key, message, signature, nil)
}

// slhdsaKey is a private key derived from its seeds once.
type slhdsaKey struct { // implements PrivateKey
	privateKey slhdsa.PrivateKey
	publicKey  []byte
}

var _ PrivateKey = slhdsaKey{} // the compiler checks that slhdsaKey implements PrivateKey

func (key slhdsaKey) PublicKey() []byte { return key.publicKey }

// Sign signs deterministically, as PrivateKey requires, with an empty context.
func (key slhdsaKey) Sign(message []byte) ([]byte, error) {
	return slhdsa.SignDeterministic(&key.privateKey, message, nil)
}
