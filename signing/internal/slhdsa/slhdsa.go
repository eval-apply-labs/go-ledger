// Package slhdsa provides the Stateless Hash-based Digital Signature Algorithm, SLH-DSA (FIPS 205), in
// its SLH-DSA-SHAKE-128f parameter set, pure signatures only.
//
// It is a copy of github.com/cloudflare/circl's sign/slhdsa at commit 31be93d, under circl's license
// (LICENSE), trimmed to what the network uses; signing/internal/README.md says what changed. Its hash is
// the copy of Keccak in signing/internal/keccak, so it uses nothing from Go's crypto packages.
//
// [FIPS 205]: https://doi.org/10.6028/NIST.FIPS.205
package slhdsa

import (
	"errors"
	"io"
)

// [GenerateKey] returns a pair of keys using the parameter set specified, from three seeds read from
// random. It returns an error if random is nil or fails. (Upstream falls back to crypto/rand when random
// is nil; this copy takes no randomness of its own.)
func GenerateKey(
	random io.Reader, id ID,
) (pub PublicKey, priv PrivateKey, err error) {
	// See FIPS 205 -- Section 10.1 -- Algorithm 21.
	if !id.IsValid() {
		return pub, priv, ErrParam
	}
	params := id.params()

	var skSeed, skPrf, pkSeed []byte
	skSeed, err = readRandom(random, params.n)
	if err != nil {
		return
	}

	skPrf, err = readRandom(random, params.n)
	if err != nil {
		return
	}

	pkSeed, err = readRandom(random, params.n)
	if err != nil {
		return
	}

	pub, priv = slhKeyGenInternal(params, skSeed, skPrf, pkSeed)

	return
}

// [SignDeterministic] returns the pure signature of the message with the
// specified context. Its randomizer is PK.seed, so one key and one message
// always give one signature.
func SignDeterministic(
	priv *PrivateKey, message, context []byte,
) (signature []byte, err error) {
	return priv.doSign(message, context, priv.publicKey.seed)
}

func (k *PrivateKey) doSign(
	message, context, addRand []byte,
) ([]byte, error) {
	// See FIPS 205 -- Section 10.2 -- Algorithm 22.
	msgPrime, err := getMsgPrime(message, context)
	if err != nil {
		return nil, err
	}

	return slhSignInternalParallel(k, msgPrime, addRand)
}

// [Verify] returns true if the pure signature of the message with the
// specified context is valid.
func Verify(key *PublicKey, message, signature, context []byte) bool {
	// See FIPS 205 -- Section 10.3 -- Algorithm 24.
	if !key.ID.IsValid() {
		return false
	}
	msgPrime, err := getMsgPrime(message, context)
	if err != nil {
		return false
	}

	return slhVerifyInternal(key, msgPrime, signature)
}

// getMsgPrime is M' of a pure signature: the byte 0, the context's length, the context, then the
// message. (Upstream also builds the pre-hash form, which this copy does not keep.)
func getMsgPrime(message, context []byte) ([]byte, error) {
	// See FIPS 205 -- Section 10.2 -- Algorithm 22 and Section 10.3 -- Algorithm 24.
	const MaxContextSize = 255
	if len(context) > MaxContextSize {
		return nil, ErrContext
	}

	return append(append(
		[]byte{0, byte(len(context))}, context...), message...,
	), nil
}

func readRandom(random io.Reader, size uint32) (out []byte, err error) {
	if random == nil {
		return nil, ErrRandom
	}
	out = make([]byte, size)
	_, err = io.ReadFull(random, out)
	return
}

var (
	ErrContext  = errors.New("sign/slhdsa: context is larger than 255 bytes")
	ErrKeySize  = errors.New("sign/slhdsa: invalid key or seed length")
	ErrMsgLen   = errors.New("sign/slhdsa: invalid message length")
	ErrParam    = errors.New("sign/slhdsa: invalid SLH-DSA parameter")
	ErrRandom   = errors.New("sign/slhdsa: no random source")
	ErrSigParse = errors.New("sign/slhdsa: failed to decode the signature")
	ErrTree     = errors.New("sign/slhdsa: invalid tree height or tree index")
	ErrWriting  = errors.New("sign/slhdsa: failed to write to a hash function")
)
