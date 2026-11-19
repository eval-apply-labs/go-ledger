package node

import (
	"errors"
	"io"
)

// A JSON body is bounded in bytes wherever it is read, but bytes alone do not bound what it decodes to:
// an element such as {} or null takes three or four bytes of JSON and, as one more vote, validator or
// update of a list, over a hundred bytes of memory, before any check of the message runs. A checkpoint
// of 64 MiB of them would decode to several gigabytes, and anyone a node fetches from could serve one.
// So a body is also bounded in values: it holds at most freeJSONValues of them, plus one for every
// bytesPerJSONValue bytes read so far. A value is counted at each '{', '[' and ',' outside a string.
// A list of at most 32 bare numbers, the form a hash takes, counts as one value: a block hash is 32 of
// them in about a hundred bytes, and would otherwise make an honest record entry look dense.
//
// The honest messages are far sparser than the bound, whatever the signature scheme: every repeated
// element carries a key or a signature. The densest is an account that sets nothing: its thirteen fields
// are about 215 bytes a value under ML-DSA-65, and about 19 under a scheme with 32-byte keys, which is
// the least room the bound leaves. With the bound, what a body decodes to is a small multiple of its
// bytes, and the outbound clients ask for no compression (see NewHTTPClient), so a peer must send
// those bytes to cost them.
const (
	freeJSONValues    = 1024
	bytesPerJSONValue = 16
	numbersOfAHash    = 32
)

// errJSONTooDense is the read error of a body that holds more values than its size allows.
var errJSONTooDense = errors.New("the JSON holds more values than its size allows")

// jsonValueCount counts the values of a JSON text as its bytes pass (see above).
type jsonValueCount struct {
	bytes, values int64
	inString      bool // inside a string, where no byte is counted
	escaped       bool // after a backslash in a string
	// numbers is -1, or, inside a list whose content so far is bare numbers, how many commas it has held:
	// they are counted only if the list turns out to hold something else, or more than a hash's numbers.
	numbers int
}

// add counts the values of the next bytes of the text, and reports whether the text is still within
// the bound.
func (count *jsonValueCount) add(text []byte) bool {
	for _, character := range text {
		switch {
		case count.inString:
			switch {
			case count.escaped:
				count.escaped = false
			case character == '\\':
				count.escaped = true
			case character == '"':
				count.inString = false
			}
		case character >= '0' && character <= '9', character == ' ', character == '\n', character == '\t', character == '\r':
		case character == ',' && count.numbers >= 0 && count.numbers < numbersOfAHash-1:
			count.numbers++
		case character == ']' && count.numbers >= 0:
			count.numbers = -1 // a list of bare numbers ends: it was one value
		default:
			if count.numbers > 0 {
				count.values += int64(count.numbers) // the list holds something else: its commas count
			}
			count.numbers = -1
			switch character {
			case '"':
				count.inString = true
			case '[':
				count.values++
				count.numbers = 0
			case '{', ',':
				count.values++
			}
		}
	}
	count.bytes += int64(len(text))
	return count.values <= freeJSONValues+count.bytes/bytesPerJSONValue
}

// jsonWithinValueBound reports whether a whole JSON text is within the bound.
func jsonWithinValueBound(text []byte) bool {
	count := jsonValueCount{numbers: -1}
	return count.add(text)
}

// boundedJSONReader reads at most maxBytes of a JSON body, and fails with errJSONTooDense once the
// body holds more values than the bytes read so far allow.
type boundedJSONReader struct { // implements io.Reader
	body  io.Reader
	count jsonValueCount
}

var _ io.Reader = (*boundedJSONReader)(nil)

// BoundedJSON is body as every JSON decoder of a node or a wallet reads one that someone else wrote:
// its first maxBytes bytes, and no more values than those bytes allow. A decoder that reads through it
// stops with an error before a dense body has cost more memory than a small multiple of its size.
func BoundedJSON(body io.Reader, maxBytes int64) io.Reader {
	return &boundedJSONReader{body: io.LimitReader(body, maxBytes), count: jsonValueCount{numbers: -1}}
}

func (reader *boundedJSONReader) Read(buffer []byte) (int, error) {
	read, err := reader.body.Read(buffer)
	if !reader.count.add(buffer[:read]) {
		return 0, errJSONTooDense
	}
	return read, err
}
