// Copyright 2014 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package keccak

// SHAKE implementation is based on FIPS PUB 202 [1]
//
// [1] https://nvlpubs.nist.gov/nistpubs/FIPS/NIST.FIPS.202.pdf

// Consts for configuring initial SHA-3 state
const (
	dsbyteShake = 0x1f
	rate256     = 136
)

// NewShake256 creates a new SHAKE256 variable-output-length ShakeHash.
// Its generic security strength is 256 bits against all attacks if
// at least 64 bytes of its output are used.
//
//go:norace
func NewShake256() State {
	return State{rate: rate256, dsbyte: dsbyteShake}
}

// ShakeSum256 writes an arbitrary-length digest of data into hash.
//
//go:norace
func ShakeSum256(hash, data []byte) {
	h := NewShake256()
	_, _ = h.Write(data)
	_, _ = h.Read(hash)
}
