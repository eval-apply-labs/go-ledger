package slhdsa

import (
	"io"

	"github.com/eval-apply-labs/go-ledger/signing/internal/keccak"
)

// [ID] identifies the supported parameter sets of SLH-DSA.
// Note that the zero value is not a valid identifier.
type ID byte

// This copy keeps one parameter set, the one the network uses; upstream has the twelve of FIPS 205.
//
//nolint:stylecheck
const (
	SHAKE_128f ID = iota + 1 // SLH-DSA-SHAKE-128f
	_MaxParams
)

// IsValid returns true if the parameter set is supported.
func (id ID) IsValid() bool { return 0 < id && id < _MaxParams }

func (id ID) String() string {
	if !id.IsValid() {
		return ErrParam.Error()
	}
	return supportedParams[id-1].name
}

// SignatureSize, PublicKeySize and SeedSize are the sizes in bytes of a signature, a public key and
// each of the three seeds of a key of the parameter set. (Not upstream: this copy's callers need them.)
func (id ID) SignatureSize() int { return id.params().SignatureSize() }
func (id ID) PublicKeySize() int { return id.params().PublicKeySize() }
func (id ID) SeedSize() int      { return int(id.params().n) }

func (id ID) params() *params {
	if !id.IsValid() {
		panic(ErrParam)
	}
	return &supportedParams[id-1]
}

// params contains all the relevant constants of a parameter set.
type params struct {
	name   string // Name of the parameter set.
	n      uint32 // Length of WOTS+ messages.
	hPrime uint32 // XMSS Merkle tree height.
	h      uint32 // Total height of a hypertree.
	d      uint32 // Hypertree has d layers of XMSS trees.
	a      uint32 // FORS signs a-bit messages.
	k      uint32 // FORS generates k private keys.
	m      uint32 // Used by HashMSG function.
	ID            // Identifier of the parameter set.
}

// Stores all the supported (read-only) parameter sets.
var supportedParams = [_MaxParams - 1]params{
	{ID: SHAKE_128f, n: 16, h: 66, d: 22, hPrime: 3, a: 6, k: 33, m: 34, name: "SLH-DSA-SHAKE-128f"},
}

// See FIPS-205, Section 11.1.
func (p *params) PRFMsg(out, skPrf, optRand, msg []byte) {
	state := keccak.NewShake256()
	concat(&state, skPrf, optRand, msg)
	_, _ = state.Read(out)
}

// See FIPS-205, Section 11.1.
func (p *params) HashMsg(out, r, msg []byte, pk *PublicKey) {
	state := keccak.NewShake256()
	concat(&state, r, pk.seed, pk.root, msg)
	_, _ = state.Read(out)
}

func concat(w io.Writer, list ...[]byte) {
	for _, li := range list {
		_, err := w.Write(li)
		if err != nil {
			panic(ErrWriting)
		}
	}
}
