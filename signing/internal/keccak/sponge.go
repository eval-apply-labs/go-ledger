// Copyright 2014 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package keccak is the Keccak sponge and SHAKE256 (FIPS 202), as SLH-DSA-SHAKE needs them, and nothing
// more. It is a copy of github.com/cloudflare/circl's internal/sha3 at commit 31be93d, itself a copy of
// golang.org/x/crypto/sha3, trimmed to SHAKE256 (see README.md for what changed). It uses nothing from
// Go's crypto packages: the network's third signature scheme does not share their code.
//
// Every function here is marked //go:norace, which the compiler documents as "the function's memory
// accesses must be ignored by the race detector". An SLH-DSA signature runs the permutation about a
// hundred thousand times, and the race detector, which the tests run under, made each signature over
// twenty times slower (1.7 s rather than 74 ms); unmarked, the test suite does not finish. Nothing is
// lost that the detector could find: a State is one hash's own, made for it and never shared between
// goroutines, so these functions touch no memory another goroutine does. Their callers, in
// signing/internal/slhdsa, are still checked.
package keccak

// spongeDirection indicates the direction bytes are flowing through the sponge.
type spongeDirection int

const (
	// spongeAbsorbing indicates that the sponge is absorbing input.
	spongeAbsorbing spongeDirection = iota

	// spongeSqueezing indicates that the sponge is being squeezed.
	spongeSqueezing
)

const (
	// maxRate is the maximum size of the internal buffer. SHAKE-256
	// currently needs the largest buffer.
	maxRate = 168
)

//go:norace
func (d *State) buf() []byte {
	return d.storage.asBytes()[d.bufo:d.bufe]
}

// State is a Keccak sponge.
type State struct {
	// Generic sponge components.
	a    [25]uint64 // main state of the hash
	rate int        // the number of bytes of state to use

	bufo int // offset of buffer in storage
	bufe int // end of buffer in storage

	// dsbyte contains the "domain separation" bits and the first bit of
	// the padding. Sections 6.1 and 6.2 of [1] separate the outputs of the
	// SHA-3 and SHAKE functions by appending bitstrings to the message.
	// Using a little-endian bit-ordering convention, these are "01" for SHA-3
	// and "1111" for SHAKE, or 00000010b and 00001111b, respectively. Then the
	// padding rule from section 5.1 is applied to pad the message to a multiple
	// of the rate, which involves adding a "1" bit, zero or more "0" bits, and
	// a final "1" bit. We merge the first "1" bit from the padding into dsbyte,
	// giving 00000110b (0x06) and 00011111b (0x1f).
	// [1] http://csrc.nist.gov/publications/drafts/fips-202/fips_202_draft.pdf
	//     "Draft FIPS 202: SHA-3 Standard: Permutation-Based Hash and
	//      Extendable-Output Functions (May 2014)"
	dsbyte byte

	storage storageBuf

	state spongeDirection // whether the sponge is absorbing or squeezing
}

// Reset clears the internal state by zeroing the sponge state and
// the byte buffer, and setting Sponge.state to absorbing.
//
//go:norace
func (d *State) Reset() {
	// Zero the permutation's state.
	for i := range d.a {
		d.a[i] = 0
	}
	d.state = spongeAbsorbing
	d.bufo = 0
	d.bufe = 0
}

// permute applies the KeccakF-1600 permutation. It handles
// any input-output buffering.
//
//go:norace
func (d *State) permute() {
	switch d.state {
	case spongeAbsorbing:
		// If we're absorbing, we need to xor the input into the state
		// before applying the permutation.
		xorIn(d, d.buf())
		d.bufe = 0
		d.bufo = 0
		KeccakF1600(&d.a, false)
	case spongeSqueezing:
		// If we're squeezing, we need to apply the permutation before
		// copying more output.
		KeccakF1600(&d.a, false)
		d.bufe = d.rate
		d.bufo = 0
		copyOut(d, d.buf())
	}
}

// pads appends the domain separation bits in dsbyte, applies
// the multi-bitrate 10..1 padding rule, and permutes the state.
//
//go:norace
func (d *State) padAndPermute(dsbyte byte) {
	// Pad with this instance's domain-separator bits. We know that there's
	// at least one byte of space in d.buf() because, if it were full,
	// permute would have been called to empty it. dsbyte also contains the
	// first one bit for the padding. See the comment in the state struct.
	zerosStart := d.bufe + 1
	d.bufe = d.rate
	buf := d.buf()
	buf[zerosStart-1] = dsbyte
	for i := zerosStart; i < d.rate; i++ {
		buf[i] = 0
	}
	// This adds the final one bit for the padding. Because of the way that
	// bits are numbered from the LSB upwards, the final bit is the MSB of
	// the last byte.
	buf[d.rate-1] ^= 0x80
	// Apply the permutation
	d.permute()
	d.state = spongeSqueezing
	d.bufe = d.rate
	copyOut(d, buf)
}

// Write absorbs more data into the hash's state. It panics if input is
// written after output has been read.
//
//go:norace
func (d *State) Write(p []byte) (written int, err error) {
	if d.state != spongeAbsorbing {
		panic("keccak: write to sponge after read")
	}
	written = len(p)

	for len(p) > 0 {
		bufl := d.bufe - d.bufo
		if bufl == 0 && len(p) >= d.rate {
			// The fast path; absorb a full "rate" bytes of input and apply the permutation.
			xorIn(d, p[:d.rate])
			p = p[d.rate:]
			KeccakF1600(&d.a, false)
		} else {
			// The slow path; buffer the input until we can fill the sponge, and then xor it in.
			todo := d.rate - bufl
			if todo > len(p) {
				todo = len(p)
			}
			d.bufe += todo
			buf := d.buf()
			copy(buf[bufl:], p[:todo])
			p = p[todo:]

			// If the sponge is full, apply the permutation.
			if d.bufe == d.rate {
				d.permute()
			}
		}
	}

	return written, nil
}

// Read squeezes an arbitrary number of bytes from the sponge.
//
//go:norace
func (d *State) Read(out []byte) (n int, err error) {
	// If we're still absorbing, pad and apply the permutation.
	if d.state == spongeAbsorbing {
		d.padAndPermute(d.dsbyte)
	}

	n = len(out)

	// Now, do the squeezing.
	for len(out) > 0 {
		buf := d.buf()
		n := copy(out, buf)
		d.bufo += n
		out = out[n:]

		// Apply the permutation if we've squeezed the sponge dry.
		if d.bufo == d.bufe {
			d.permute()
		}
	}

	return
}
