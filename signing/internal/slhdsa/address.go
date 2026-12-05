package slhdsa

import "encoding/binary"

// See FIPS 205 -- Section 4.2
// Functions and Addressing

type addrType = uint32

const (
	addressWotsHash = addrType(iota)
	addressWotsPk
	addressTree
	addressForsTree
	addressForsRoots
	addressWotsPrf
	addressForsPrf
)

// The SHAKE parameter sets use the full 32-byte address. Upstream also has the SHA2 sets' 22-byte
// compressed one, at offset 0; this copy keeps the offset field, always 10, so the methods below read
// as upstream's do.
const addressSizeNonCompressed = 32

type address struct {
	b []byte
	o int
}

func (p *params) addressSize() uint32 { return addressSizeNonCompressed }

func (p *params) addressOffset() int { return 10 }

func (p *params) NewAddress() (a address) {
	var m [addressSizeNonCompressed]byte
	a.b = m[:p.addressSize()]
	a.o = p.addressOffset()
	return
}

func (a *address) fromBytes(p *params, c *cursor) {
	a.b = c.Next(p.addressSize())
	a.o = p.addressOffset()
}

func (a *address) Set(x address)              { copy(a.b, x.b); a.o = x.o }
func (a *address) Clear()                     { clearSlice(&a.b); a.o = 0 }
func (a *address) SetKeyPairAddress(i uint32) { binary.BigEndian.PutUint32(a.b[a.o+10:], i) }
func (a *address) SetChainAddress(i uint32)   { binary.BigEndian.PutUint32(a.b[a.o+14:], i) }
func (a *address) SetTreeHeight(i uint32)     { binary.BigEndian.PutUint32(a.b[a.o+14:], i) }
func (a *address) SetHashAddress(i uint32)    { binary.BigEndian.PutUint32(a.b[a.o+18:], i) }
func (a *address) SetTreeIndex(i uint32)      { binary.BigEndian.PutUint32(a.b[a.o+18:], i) }
func (a *address) GetKeyPairAddress() uint32  { return binary.BigEndian.Uint32(a.b[a.o+10:]) }
func (a *address) SetLayerAddress(l addrType) { binary.BigEndian.PutUint32(a.b[0:], l) }

func (a *address) SetTreeAddress(t [3]uint32) {
	binary.BigEndian.PutUint32(a.b[4:], t[2])
	binary.BigEndian.PutUint32(a.b[8:], t[1])
	binary.BigEndian.PutUint32(a.b[12:], t[0])
}

func (a *address) SetTypeAndClear(t uint32) {
	binary.BigEndian.PutUint32(a.b[16:], t)
	clear(a.b[a.o+10:])
}
