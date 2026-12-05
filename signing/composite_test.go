package signing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

// compositeParts are the network scheme's components, in order, and where each one's parts sit in a
// composite public key, private key and signature.
var compositeParts = []struct {
	component
	publicKey, privateKey, signature [2]int // [start, end) in the composite's bytes
}{
	{mldsa65{}, [2]int{0, 1952}, [2]int{0, 32}, [2]int{0, 3309}},
	{ed25519Scheme{}, [2]int{1952, 1984}, [2]int{32, 64}, [2]int{3309, 3373}},
	{slhdsaShake128f{}, [2]int{1984, 2016}, [2]int{64, 112}, [2]int{3373, 20461}},
}

func cut(data []byte, span [2]int) []byte { return bytes.Clone(data[span[0]:span[1]]) }

// spliced is a copy of data with replacement in place of the bytes span covers.
func spliced(data []byte, span [2]int, replacement []byte) []byte {
	return append(append(bytes.Clone(data[:span[0]]), replacement...), data[span[1]:]...)
}

// The network's scheme is the composite ML-DSA-65+Ed25519+SLH-DSA-SHAKE-128f, and these are its facts:
// its sizes in bytes and in base64, its layout (each component's part where compositeParts puts it),
// and that each part of a signature is that component's signature over the labelled message, never over
// the bare one.
func TestCompositeFacts(t *testing.T) {
	scheme := NetworkScheme()
	if scheme != Scheme(networkScheme) || scheme.Name() != "ML-DSA-65+Ed25519+SLH-DSA-SHAKE-128f" {
		t.Fatalf("the network's scheme is %T named %q, want the composite ML-DSA-65+Ed25519+SLH-DSA-SHAKE-128f", scheme, scheme.Name())
	}
	if scheme.SignatureSize() != 20461 || SignatureBase64Length(scheme) != 27284 {
		t.Fatalf("a %d-byte signature (%d characters), want 20461 (27284)", scheme.SignatureSize(), SignatureBase64Length(scheme))
	}
	if scheme.PublicKeySize() != 2016 || PublicKeyBase64Length(scheme) != 2688 {
		t.Fatalf("a %d-byte public key (%d characters), want 2016 (2688)", scheme.PublicKeySize(), PublicKeyBase64Length(scheme))
	}
	publicKey, privateKey, err := scheme.GenerateKey()
	if err != nil || len(publicKey) != 2016 || len(privateKey) != 112 || len(base64.StdEncoding.EncodeToString(privateKey)) != 152 {
		t.Fatalf("a %d-byte public key and a %d-byte private key (%v), want 2016 and 112 (152 characters)", len(publicKey), len(privateKey), err)
	}
	key, err := scheme.ParsePrivateKey(privateKey)
	if err != nil || !bytes.Equal(key.PublicKey(), publicKey) {
		t.Fatalf("the private key does not parse back to its public key (%v)", err)
	}
	message := Preimage("mainnet", DomainPayment, []byte("x"))
	signature, err := key.Sign(message)
	if err != nil || !scheme.Verify(publicKey, message, signature) {
		t.Fatalf("the signature does not verify (%v)", err)
	}
	labelled := networkScheme.labelled(message)
	for _, part := range compositeParts {
		if part.PublicKeySize() != part.publicKey[1]-part.publicKey[0] || part.privateKeySize() != part.privateKey[1]-part.privateKey[0] ||
			part.SignatureSize() != part.signature[1]-part.signature[0] {
			t.Errorf("%s's sizes are not the layout's", part.Name())
		}
		partKey, err := part.ParsePrivateKey(cut(privateKey, part.privateKey))
		if err != nil || !bytes.Equal(partKey.PublicKey(), cut(publicKey, part.publicKey)) {
			t.Errorf("the %s part of the private key does not derive the %s part of the public key (%v)", part.Name(), part.Name(), err)
		}
		partPublicKey, partSignature := cut(publicKey, part.publicKey), cut(signature, part.signature)
		if !part.Verify(partPublicKey, labelled, partSignature) || part.Verify(partPublicKey, message, partSignature) {
			t.Errorf("the %s part of the signature is not that scheme's signature over the labelled message alone", part.Name())
		}
	}
}

// The point of the composite: a forger who has broken any one component outright, or any two, and holds
// the victim's private keys of them, still cannot sign for the victim. For each such set of broken
// components, the forger signs each broken part with the victim's own key, and fills each other part
// with all it can get: zeros, that component's signature by a key of its own, and the victim's genuine
// signature of another message (a replay). Each broken part passes its component alone, as a check on
// the premise, and the composite refuses every forgery.
func TestCompositeStandsWhileAnyTwoComponentsAreBroken(t *testing.T) {
	scheme := NetworkScheme()
	victimPublicKey, victimPrivateKey, err := scheme.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	victim, _ := scheme.ParsePrivateKey(victimPrivateKey)
	signed := Preimage("mainnet", DomainPayment, []byte("victim"), []byte("1.00"), []byte("bakery"))
	wanted := Preimage("mainnet", DomainPayment, []byte("victim"), []byte("1000000.00"), []byte("mallory"))
	genuine, _ := victim.Sign(signed)
	if !scheme.Verify(victimPublicKey, signed, genuine) {
		t.Fatal("premise: the victim's genuine signature verifies")
	}
	labelled := networkScheme.labelled(wanted)
	// For each component: the forger's signature with the victim's stolen key, and with a key of its own.
	stolen, own := make([][]byte, len(compositeParts)), make([][]byte, len(compositeParts))
	for i, part := range compositeParts {
		stolenKey, _ := part.ParsePrivateKey(cut(victimPrivateKey, part.privateKey))
		stolen[i], _ = stolenKey.Sign(labelled)
		if !part.Verify(cut(victimPublicKey, part.publicKey), labelled, stolen[i]) {
			t.Fatalf("premise: with %s broken, the forger's %s signature passes %s alone", part.Name(), part.Name(), part.Name())
		}
		_, ownSeed, _ := part.GenerateKey()
		ownKey, _ := part.ParsePrivateKey(ownSeed)
		own[i], _ = ownKey.Sign(labelled)
	}
	for brokenSet := 1; brokenSet < 1<<len(compositeParts)-1; brokenSet++ { // every nonempty set but all
		var broken []string
		for i, part := range compositeParts {
			if brokenSet>>i&1 == 1 {
				broken = append(broken, part.Name())
			}
		}
		for _, fill := range []string{"zeros", "the forger's own", "a replay of the victim's"} {
			forgery := make([]byte, scheme.SignatureSize())
			for i, part := range compositeParts {
				switch {
				case brokenSet>>i&1 == 1:
					forgery = spliced(forgery, part.signature, stolen[i])
				case fill == "the forger's own":
					forgery = spliced(forgery, part.signature, own[i])
				case fill == "a replay of the victim's":
					forgery = spliced(forgery, part.signature, cut(genuine, part.signature))
				}
			}
			if scheme.Verify(victimPublicKey, wanted, forgery) {
				t.Errorf("with %s broken, a forgery whose other parts are %s verified", strings.Join(broken, " and "), fill)
			}
		}
	}
}

// A component's signature is a part of a composite one only if it signed the labelled message. A
// signature by the right key over the bare message, as the component alone would make it, elsewhere
// and with the same key, is refused in its place. So is the signature under a key with any part swapped
// for another key's.
func TestCompositeRefusesAComponentSignatureOfTheBareMessage(t *testing.T) {
	scheme := NetworkScheme()
	publicKey, privateKey, _ := scheme.GenerateKey()
	key, _ := scheme.ParsePrivateKey(privateKey)
	message := Preimage("mainnet", DomainPayment, []byte("x"))
	signature, _ := key.Sign(message)
	for _, part := range compositeParts {
		partKey, _ := part.ParsePrivateKey(cut(privateKey, part.privateKey))
		bare, _ := partKey.Sign(message)
		if !part.Verify(cut(publicKey, part.publicKey), message, bare) {
			t.Fatalf("premise: the %s signature of the bare message verifies under %s alone", part.Name(), part.Name())
		}
		if scheme.Verify(publicKey, message, spliced(signature, part.signature, bare)) {
			t.Errorf("a %s signature of the bare message passed as the composite's %s part", part.Name(), part.Name())
		}
	}
	otherPublicKey, _, _ := scheme.GenerateKey()
	for _, part := range compositeParts {
		mixedKey := spliced(publicKey, part.publicKey, cut(otherPublicKey, part.publicKey))
		if scheme.Verify(mixedKey, message, signature) {
			t.Errorf("the signature verified under a key whose %s part is another key's", part.Name())
		}
	}
}

// Every byte of every part counts: a signature with one bit flipped at the start, the middle or the end
// of any part is refused.
func TestCompositeRefusesATamperedPart(t *testing.T) {
	scheme := NetworkScheme()
	publicKey, privateKey, _ := scheme.GenerateKey()
	key, _ := scheme.ParsePrivateKey(privateKey)
	message := Preimage("mainnet", DomainPayment, []byte("x"))
	signature, _ := key.Sign(message)
	for _, part := range compositeParts {
		for _, offset := range []int{part.signature[0], (part.signature[0] + part.signature[1]) / 2, part.signature[1] - 1} {
			tampered := bytes.Clone(signature)
			tampered[offset] ^= 1
			if scheme.Verify(publicKey, message, tampered) {
				t.Errorf("a signature with byte %d, in its %s part, changed verified", offset, part.Name())
			}
		}
	}
}

// ValidatePublicKey refuses a key of another size, saying so, the sizes of the earlier networks' keys
// among them, and a key with a part its component refuses, with the component's reason. Verify refuses
// each of those keys. Under a key whose Ed25519 part is the identity, crypto/ed25519 takes the forgery
// R = the identity, S = 0 for every message; the composite refuses it, though the other parts are the
// key holder's genuine signatures.
func TestCompositeValidatePublicKey(t *testing.T) {
	scheme := NetworkScheme()
	publicKey, privateKey, _ := scheme.GenerateKey()
	key, _ := scheme.ParsePrivateKey(privateKey)
	message := Preimage("mainnet", DomainPayment, []byte("x"))
	signature, _ := key.Sign(message)
	if err := scheme.ValidatePublicKey(publicKey); err != nil {
		t.Fatalf("a genuine key was refused: %v", err)
	}
	for _, size := range []int{0, 32, 1952, 1984, 2015, 2017, 2 * 2016} {
		err := scheme.ValidatePublicKey(make([]byte, size))
		if want := fmt.Sprintf("a public key is 2016 bytes, not %d", size); err == nil || err.Error() != want {
			t.Errorf("a %d-byte key: %v, want %q", size, err, want)
		}
	}
	mldsaPart, ed25519Part := compositeParts[0], compositeParts[1]
	identity := mustDecodeHex("0100000000000000000000000000000000000000000000000000000000000000")
	for what, weak := range map[string]struct {
		publicKey []byte
		reason    string
	}{
		"an all-zero ML-DSA-65 part":     {spliced(publicKey, mldsaPart.publicKey, make([]byte, 1952)), "its ML-DSA-65 key is refused: a weak key"},
		"an Ed25519 part of small order": {spliced(publicKey, ed25519Part.publicKey, identity), "its Ed25519 key is refused: it is a point of small order"},
		"an Ed25519 part with y = p":     {spliced(publicKey, ed25519Part.publicKey, encodeY(fieldPrime)), "its Ed25519 key is refused: its y coordinate is not below"},
	} {
		if err := scheme.ValidatePublicKey(weak.publicKey); err == nil || !strings.HasPrefix(err.Error(), weak.reason) {
			t.Errorf("%s: refused with %v, want %q", what, err, weak.reason)
		}
		if ValidatePublicKeyBase64(scheme, base64.StdEncoding.EncodeToString(weak.publicKey)) == nil {
			t.Errorf("%s passed ValidatePublicKeyBase64", what)
		}
		if scheme.Verify(weak.publicKey, message, signature) {
			t.Errorf("%s: the signature verified", what)
		}
	}
	weakKey := spliced(publicKey, ed25519Part.publicKey, identity)
	forgedEd25519 := append(bytes.Clone(identity), make([]byte, 32)...)
	forged := 0
	for i := range 4 {
		message := Preimage("mainnet", DomainPayment, []byte{byte(i)})
		labelled := networkScheme.labelled(message)
		if !ed25519.Verify(identity, labelled, forgedEd25519) {
			t.Fatal("premise: crypto/ed25519 takes the forgery under the identity, for every message")
		}
		genuine, _ := key.Sign(message)
		if scheme.Verify(weakKey, message, spliced(genuine, ed25519Part.signature, forgedEd25519)) {
			forged++
		}
	}
	if forged > 0 {
		t.Errorf("under a key whose Ed25519 part is the identity, the forgery verified for %d of 4 messages", forged)
	}
}

// A composite private key is the components' private keys one after another: ML-DSA-65's 32-byte seed,
// Ed25519's, and SLH-DSA-SHAKE-128f's three 16-byte seeds, 112 bytes in all, each drawn apart. Every
// other length is refused, the private keys of the earlier networks among them: the ML-DSA-65 network's
// 32-byte seed and the two-scheme composite's 64 bytes.
func TestCompositePrivateKeyIsItsComponentsSeeds(t *testing.T) {
	scheme := NetworkScheme()
	_, privateKey, err := scheme.GenerateKey()
	if err != nil || len(privateKey) != 112 {
		t.Fatalf("GenerateKey returned a %d-byte private key (%v), want 112", len(privateKey), err)
	}
	if bytes.Equal(privateKey[:16], privateKey[32:48]) || bytes.Equal(privateKey[:16], privateKey[64:80]) || bytes.Equal(privateKey[32:48], privateKey[64:80]) {
		t.Fatal("two components' seeds are the same")
	}
	for _, size := range []int{0, 32, 64, 111, 113} {
		_, err := scheme.ParsePrivateKey(make([]byte, size))
		if want := fmt.Sprintf("a private key is 112 bytes, not %d", size); err == nil || err.Error() != want {
			t.Errorf("a %d-byte private key: %v, want %q", size, err, want)
		}
		if _, err := NewSigner(scheme, "mainnet", make([]byte, size)); err == nil {
			t.Errorf("a signer was built from a %d-byte private key", size)
		}
	}
}

// A known answer: the private key of the bytes 0 to 111 derives the public key, and signs the payment
// preimage below with the signature, whose SHA-256 are below. It pins the composite's layout and label,
// which every node and every wallet of a network must share: any change to either is a new network.
func TestCompositeKnownAnswer(t *testing.T) {
	privateKey := make([]byte, 112)
	for i := range privateKey {
		privateKey[i] = byte(i)
	}
	key, err := NetworkScheme().ParsePrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	message := Preimage("mainnet", DomainPayment, []byte("alice"), []byte("1.00"), []byte("bob"))
	signature, err := key.Sign(message)
	if err != nil || !NetworkScheme().Verify(key.PublicKey(), message, signature) {
		t.Fatalf("the known key's signature does not verify (%v)", err)
	}
	const (
		wantPublicKey = "bb4e6b1a3e2a0632f4625cf5f4df8be17abb66c1ea140b0db4f9a9f0746e79a7"
		wantSignature = "9e09f2bec2c9a0606c36e242dbd9577b1393db7cbe8b5a3aac39de77dd6c2a3f"
		// TestMLDSA65KnownKey's: the ML-DSA-65 part is the key the seed 0..31 derives alone.
		wantMLDSA65Part = "d666806e11cee19a7c989f7445f90dd419cf4d2d51db8c0fdb4c0f0a542238c9"
	)
	if digest := fmt.Sprintf("%x", sha256.Sum256(key.PublicKey()[:1952])); digest != wantMLDSA65Part {
		t.Errorf("the ML-DSA-65 part of the public key has SHA-256 %s, want %s", digest, wantMLDSA65Part)
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256(key.PublicKey())); digest != wantPublicKey {
		t.Errorf("the private key 0..111 derives a public key whose SHA-256 is %s, want %s", digest, wantPublicKey)
	}
	if digest := fmt.Sprintf("%x", sha256.Sum256(signature)); digest != wantSignature {
		t.Errorf("its signature's SHA-256 is %s, want %s", digest, wantSignature)
	}
}
