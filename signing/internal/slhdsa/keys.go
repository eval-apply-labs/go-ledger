package slhdsa

import "bytes"

// [PrivateKey] stores a private key of the SLH-DSA scheme.
type PrivateKey struct {
	seed, prfKey []byte
	publicKey    PublicKey
	ID
}

func (p *params) PrivateKeySize() int { return int(2*p.n) + p.PublicKeySize() }

func (k *PrivateKey) fromBytes(p *params, c *cursor) bool {
	k.ID = p.ID
	k.seed = c.Next(p.n)
	k.prfKey = c.Next(p.n)
	return k.publicKey.fromBytes(p, c) && k.publicKey.ID == k.ID
}

func (k PrivateKey) PublicKey() (pub PublicKey) {
	params := k.ID.params()
	c := cursor(make([]byte, params.PublicKeySize()))
	pub.fromBytes(params, &c)
	copy(pub.seed, k.publicKey.seed)
	copy(pub.root, k.publicKey.root)
	return
}

// Bytes returns the private key in FIPS 205's form: SK.seed, SK.prf, PK.seed and PK.root, n bytes each.
// (Upstream marshals it with golang.org/x/crypto/cryptobyte; this copy writes the bytes itself.)
func (k PrivateKey) Bytes() []byte {
	return bytes.Join([][]byte{k.seed, k.prfKey, k.publicKey.seed, k.publicKey.root}, nil)
}

// [PublicKey] stores a public key of the SLH-DSA scheme.
type PublicKey struct {
	seed, root []byte
	ID
}

func (p *params) PublicKeySize() int { return int(2 * p.n) }

func (k *PublicKey) fromBytes(p *params, c *cursor) bool {
	k.ID = p.ID
	k.seed = c.Next(p.n)
	k.root = c.Next(p.n)
	return len(*c) == 0
}

// Bytes returns the public key in FIPS 205's form: PK.seed, then PK.root, n bytes each.
func (k PublicKey) Bytes() []byte { return bytes.Join([][]byte{k.seed, k.root}, nil) }

// NewPublicKey reads a public key of the parameter set id from its FIPS 205 form, PK.seed then PK.root.
// Every 2n bytes are a key, in one encoding. It copies b.
func NewPublicKey(id ID, b []byte) (PublicKey, error) {
	if !id.IsValid() {
		return PublicKey{}, ErrParam
	}
	p := id.params()
	if len(b) != p.PublicKeySize() {
		return PublicKey{}, ErrKeySize
	}
	var key PublicKey
	c := cursor(bytes.Clone(b))
	key.fromBytes(p, &c)
	return key, nil
}

// NewKeyFromSeeds derives the key pair of the parameter set id from its three n-byte seeds, as FIPS
// 205's slh_keygen_internal (Algorithm 18) does, and as GenerateKey does with seeds it reads. It copies
// the seeds.
func NewKeyFromSeeds(id ID, skSeed, skPrf, pkSeed []byte) (PublicKey, PrivateKey, error) {
	if !id.IsValid() {
		return PublicKey{}, PrivateKey{}, ErrParam
	}
	p := id.params()
	for _, seed := range [][]byte{skSeed, skPrf, pkSeed} {
		if len(seed) != int(p.n) {
			return PublicKey{}, PrivateKey{}, ErrKeySize
		}
	}
	pub, priv := slhKeyGenInternal(p, bytes.Clone(skSeed), bytes.Clone(skPrf), bytes.Clone(pkSeed))
	return pub, priv, nil
}
