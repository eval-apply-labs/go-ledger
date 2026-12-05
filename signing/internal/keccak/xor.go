// Copyright 2015 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package keccak

import "encoding/binary"

// This is upstream's portable path (xor.go and xor_generic.go), on every platform: upstream's
// xor_unaligned.go, which reads the buffer through package unsafe on amd64, 386 and ppc64le, is not
// copied.

// A storageBuf is an aligned array of maxRate bytes.
type storageBuf [maxRate]byte

//go:norace
func (b *storageBuf) asBytes() *[maxRate]byte {
	return (*[maxRate]byte)(b)
}

// xorIn xors the bytes in buf into the state; it
// makes no non-portable assumptions about memory layout
// or alignment.
//
//go:norace
func xorIn(d *State, buf []byte) {
	n := len(buf) / 8

	for i := 0; i < n; i++ {
		a := binary.LittleEndian.Uint64(buf)
		d.a[i] ^= a
		buf = buf[8:]
	}
}

// copyOut copies ulint64s to a byte buffer.
//
//go:norace
func copyOut(d *State, b []byte) {
	for i := 0; len(b) >= 8; i++ {
		binary.LittleEndian.PutUint64(b, d.a[i])
		b = b[8:]
	}
}
