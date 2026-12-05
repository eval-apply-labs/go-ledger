package signing

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// component is a Scheme a composite is made of. Its public keys and its stored private keys have one
// size each, so a composite key splits into its components' keys by size alone.
type component interface {
	Scheme
	privateKeySize() int
}

// composite is a signature scheme made of several component schemes. A composite key holds one key of
// each component, and a composite signature holds one signature by each. Verify takes a signature only
// if every component's signature verifies. So forging a composite signature needs a forgery under every
// component. If one component's mathematics breaks, the others still stand, and so does the composite:
// a lattice attack on ML-DSA leaves Ed25519, and a quantum computer that breaks Ed25519 leaves ML-DSA.
//
// The layout is the components' parts one after another, in the order the composite names them, each
// at its fixed size: the public key is their public keys, the stored private key their stored private
// keys (for ML-DSA-65 and Ed25519, two independent 32-byte seeds), and the signature their
// signatures. Every part has one encoding, as each component's ValidatePublicKey requires, so the
// composite key has one too.
//
// Each component signs the message behind the composite's label (compositeLabel), never the message
// alone. So a component's signature cut out of a composite one is not a signature under that component
// alone over the message, and a signature under the component alone, made elsewhere with the same key,
// is not a part of a composite one. Each component hashes the message itself, with its own hash (ML-DSA
// with SHAKE256, Ed25519 with SHA-512). No hash is shared, so a broken hash breaks one component only.
//
// A composite is built once (newComposite) and never changes, so it is safe from many goroutines at
// once, as its components and their keys are. It is used by pointer: a Scheme is sometimes compared,
// and a struct with a slice in it cannot be.
type composite struct { // implements Scheme
	name       string
	label      []byte // the prefix every component signs before the message
	components []component
	// The composite's sizes: the sums of the components'.
	publicKeySize, privateKeySize, signatureSize int
}

var _ Scheme = (*composite)(nil) // the compiler checks that *composite implements Scheme

// compositeLabel is the protocol tag of a composite's label. The label is that tag and the composite's
// name, each length-prefixed as in Preimage, so the label binds every component, by name and in order.
const compositeLabel = "hypernode/composite-signature/v1"

// newComposite makes the composite of components, in that order. Its name is their names joined by +,
// such as "ML-DSA-65+Ed25519".
func newComposite(components ...component) *composite {
	scheme := &composite{components: components}
	names := make([]string, len(components))
	for i, part := range components {
		names[i] = part.Name()
		scheme.publicKeySize += part.PublicKeySize()
		scheme.privateKeySize += part.privateKeySize()
		scheme.signatureSize += part.SignatureSize()
	}
	scheme.name = strings.Join(names, "+")
	for _, piece := range []string{compositeLabel, scheme.name} {
		scheme.label = binary.BigEndian.AppendUint32(scheme.label, uint32(len(piece)))
		scheme.label = append(scheme.label, piece...)
	}
	return scheme
}

func (scheme *composite) Name() string { return scheme.name }

func (scheme *composite) SignatureSize() int { return scheme.signatureSize }

func (scheme *composite) PublicKeySize() int { return scheme.publicKeySize }

// split cuts data, whose size the caller has checked is the sum of size over the components, into one
// part per component, each of size(component) bytes. The parts share data's memory.
func (scheme *composite) split(data []byte, size func(component) int) [][]byte {
	parts := make([][]byte, len(scheme.components))
	for i, part := range scheme.components {
		parts[i], data = data[:size(part)], data[size(part):]
	}
	return parts
}

func publicKeySizeOf(part component) int  { return part.PublicKeySize() }
func privateKeySizeOf(part component) int { return part.privateKeySize() }
func signatureSizeOf(part component) int  { return part.SignatureSize() }

// labelled is what every component signs for message: the composite's label, then the message.
func (scheme *composite) labelled(message []byte) []byte {
	return append(append(make([]byte, 0, len(scheme.label)+len(message)), scheme.label...), message...)
}

// ValidatePublicKey takes a key of exactly the composite's size whose every part its component takes.
// Otherwise its error says why, with the component's reason for the part it refuses.
func (scheme *composite) ValidatePublicKey(publicKey []byte) error {
	if len(publicKey) != scheme.publicKeySize {
		return fmt.Errorf("a public key is %d bytes, not %d", scheme.publicKeySize, len(publicKey))
	}
	for i, part := range scheme.split(publicKey, publicKeySizeOf) {
		if err := scheme.components[i].ValidatePublicKey(part); err != nil {
			return fmt.Errorf("its %s key is refused: %w", scheme.components[i].Name(), err)
		}
	}
	return nil
}

// GenerateKey makes a fresh key for each component, each from its own draw of crypto/rand, so no
// component's key says anything about another's.
func (scheme *composite) GenerateKey() (publicKey, privateKey []byte, err error) {
	for _, part := range scheme.components {
		partPublicKey, partPrivateKey, err := part.GenerateKey()
		if err != nil {
			return nil, nil, err
		}
		publicKey = append(publicKey, partPublicKey...)
		privateKey = append(privateKey, partPrivateKey...)
	}
	return publicKey, privateKey, nil
}

// ParsePrivateKey parses each component's part of a stored private key of exactly the composite's size,
// and refuses any other size: the 32-byte seed of the ML-DSA-65 network before this one among them.
func (scheme *composite) ParsePrivateKey(privateKey []byte) (PrivateKey, error) {
	if len(privateKey) != scheme.privateKeySize {
		return nil, fmt.Errorf("a private key is %d bytes, not %d", scheme.privateKeySize, len(privateKey))
	}
	key := compositeKey{scheme: scheme, keys: make([]PrivateKey, len(scheme.components))}
	for i, part := range scheme.split(privateKey, privateKeySizeOf) {
		parsedKey, err := scheme.components[i].ParsePrivateKey(part)
		if err != nil {
			return nil, fmt.Errorf("its %s key: %w", scheme.components[i].Name(), err)
		}
		key.keys[i] = parsedKey
		key.publicKey = append(key.publicKey, parsedKey.PublicKey()...)
	}
	return key, nil
}

// Verify reports whether every component's signature verifies under its part of publicKey, over the
// labelled message. It refuses a key or a signature of any size but the composite's before any work,
// and stops at the first part that fails. Each component's Verify refuses every key its
// ValidatePublicKey refuses, so the composite's refuses every key the composite's ValidatePublicKey
// refuses.
func (scheme *composite) Verify(publicKey, message, signature []byte) bool {
	if len(publicKey) != scheme.publicKeySize || len(signature) != scheme.signatureSize {
		return false
	}
	labelled := scheme.labelled(message)
	signatures := scheme.split(signature, signatureSizeOf)
	for i, part := range scheme.split(publicKey, publicKeySizeOf) {
		if !scheme.components[i].Verify(part, labelled, signatures[i]) {
			return false
		}
	}
	return true
}

// compositeKey is a composite private key: each component's parsed key, and the composite public key.
type compositeKey struct { // implements PrivateKey
	scheme    *composite
	keys      []PrivateKey // one per component, in the composite's order
	publicKey []byte
}

var _ PrivateKey = compositeKey{} // the compiler checks that compositeKey implements PrivateKey

func (key compositeKey) PublicKey() []byte { return key.publicKey }

// Sign has every component sign the labelled message, and returns their signatures one after another.
// It is deterministic, as every component's Sign is.
func (key compositeKey) Sign(message []byte) ([]byte, error) {
	labelled := key.scheme.labelled(message)
	signature := make([]byte, 0, key.scheme.signatureSize)
	for i, partKey := range key.keys {
		part, err := partKey.Sign(labelled)
		if err != nil {
			return nil, err
		}
		if want := key.scheme.components[i].SignatureSize(); len(part) != want {
			return nil, fmt.Errorf("its %s key made a %d-byte signature, not %d", key.scheme.components[i].Name(), len(part), want)
		}
		signature = append(signature, part...)
	}
	return signature, nil
}
