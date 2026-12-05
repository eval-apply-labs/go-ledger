package keccak

import (
	"bytes"
	"compress/gzip"
	"crypto/sha3"
	"encoding/hex"
	"encoding/json"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
)

// The SHAKE256 vectors of the Keccak team's ShortMsgKATs, as golang.org/x/crypto/sha3 and circl keep
// them (testdata/shake256_kats.json.gz, the SHAKE256 entries of circl's keccakKats.json.deflate): 256
// messages of 0 to 255 bytes, each with 512 bytes of output.
func TestShake256KnownAnswers(t *testing.T) {
	file, err := os.Open("testdata/shake256_kats.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	var kats struct {
		SHAKE256 []struct {
			Digest  string `json:"digest"`
			Length  int64  `json:"length"`
			Message string `json:"message"`
		}
	}
	if err := json.NewDecoder(reader).Decode(&kats); err != nil {
		t.Fatal(err)
	}
	if len(kats.SHAKE256) != 256 {
		t.Fatalf("%d vectors, want 256", len(kats.SHAKE256))
	}
	for _, kat := range kats.SHAKE256 {
		message, err := hex.DecodeString(kat.Message)
		if err != nil {
			t.Fatal(err)
		}
		digest := make([]byte, len(kat.Digest)/2)
		ShakeSum256(digest, message[:kat.Length/8])
		if got := strings.ToUpper(hex.EncodeToString(digest)); got != kat.Digest {
			t.Fatalf("the %d-bit message %s: got %s, want %s", kat.Length, kat.Message, got, kat.Digest)
		}
	}
}

// The copy gives what the standard library's SHAKE256 gives, for messages around the rate (136 bytes)
// and its multiples, written whole or in pieces, and read whole or in pieces. The standard library is
// only the reference here: the code under test never calls it.
func TestShake256MatchesTheStandardLibrary(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, size := range []int{0, 1, 135, 136, 137, 271, 272, 273, 1000, 5000} {
		message := make([]byte, size)
		for i := range message {
			message[i] = byte(random.Uint32())
		}
		want := sha3.SumSHAKE256(message, 600)

		whole := make([]byte, 600)
		ShakeSum256(whole, message)

		pieces := NewShake256()
		for rest := message; len(rest) > 0; {
			n := min(len(rest), 1+random.IntN(150))
			pieces.Write(rest[:n])
			rest = rest[n:]
		}
		var read []byte
		for len(read) < 600 {
			chunk := make([]byte, min(600-len(read), 1+random.IntN(200)))
			pieces.Read(chunk)
			read = append(read, chunk...)
		}
		if !bytes.Equal(whole, want) || !bytes.Equal(read, want) {
			t.Fatalf("a %d-byte message: the copy disagrees with crypto/sha3", size)
		}

		pieces.Reset()
		pieces.Write(message)
		again := make([]byte, 600)
		pieces.Read(again)
		if !bytes.Equal(again, want) {
			t.Fatalf("a %d-byte message after Reset: the copy disagrees with crypto/sha3", size)
		}
	}
}
