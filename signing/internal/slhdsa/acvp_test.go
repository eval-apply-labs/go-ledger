package slhdsa

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// The tests of the copy against NIST's ACVP vectors for SLH-DSA-SHAKE-128f (FIPS 205): key generation,
// signing (pure and internal, deterministic and randomized) and verification, every test NIST gives for
// the parameter set but the pre-hashed ones, which this copy does not keep. The vectors are NIST
// ACVP-Server v1.1.0.38's gen-val/json-files/SLH-DSA-{keyGen,sigGen,sigVer}-FIPS205, as circl keeps them,
// filtered to this parameter set with each test's expected result merged in (testdata/acvp_*.json.gz;
// signing/internal/README.md says how). Upstream's harness is circl's sign/slhdsa/acvp_test.go.

// hexBytes is a byte string written in hex in the vectors.
type hexBytes []byte

func (h *hexBytes) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	decoded, err := hex.DecodeString(text)
	*h = decoded
	return err
}

func readVectors(t *testing.T, name string, into any) {
	t.Helper()
	file, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(reader).Decode(into); err != nil {
		t.Fatal(err)
	}
}

func idOf(t *testing.T, parameterSet string) ID {
	t.Helper()
	if parameterSet != SHAKE_128f.String() {
		t.Fatalf("a vector of %s, want only %s", parameterSet, SHAKE_128f)
	}
	return SHAKE_128f
}

func TestACVPKeyGen(t *testing.T) {
	var vectors struct {
		TestGroups []struct {
			ParameterSet string `json:"parameterSet"`
			Tests        []struct {
				TcID   int      `json:"tcId"`
				SkSeed hexBytes `json:"skSeed"`
				SkPrf  hexBytes `json:"skPrf"`
				PkSeed hexBytes `json:"pkSeed"`
				WantSk hexBytes `json:"want_sk"`
				WantPk hexBytes `json:"want_pk"`
			} `json:"tests"`
		} `json:"testGroups"`
	}
	readVectors(t, "acvp_keyGen.json.gz", &vectors)
	count := 0
	for _, group := range vectors.TestGroups {
		id := idOf(t, group.ParameterSet)
		for _, test := range group.Tests {
			count++
			pub, priv, err := NewKeyFromSeeds(id, test.SkSeed, test.SkPrf, test.PkSeed)
			if err != nil || !bytes.Equal(priv.Bytes(), test.WantSk) || !bytes.Equal(pub.Bytes(), test.WantPk) {
				t.Errorf("tcId %d: the key pair differs from NIST's (%v)", test.TcID, err)
			}
			seeds := bytes.NewReader(bytes.Join([][]byte{test.SkSeed, test.SkPrf, test.PkSeed}, nil))
			generated, _, err := GenerateKey(seeds, id)
			if err != nil || !bytes.Equal(generated.Bytes(), test.WantPk) {
				t.Errorf("tcId %d: GenerateKey from the same seeds made another public key (%v)", test.TcID, err)
			}
		}
	}
	if count != 10 {
		t.Fatalf("%d keyGen vectors, want 10", count)
	}
}

func TestACVPSigGen(t *testing.T) {
	var vectors struct {
		TestGroups []struct {
			ParameterSet  string `json:"parameterSet"`
			Interface     string `json:"signatureInterface"`
			PreHash       string `json:"preHash"`
			Deterministic bool   `json:"deterministic"`
			Tests         []struct {
				TcID    int      `json:"tcId"`
				Sk      hexBytes `json:"sk"`
				Message hexBytes `json:"message"`
				Context hexBytes `json:"context"`
				AddRand hexBytes `json:"additionalRandomness"`
				Want    hexBytes `json:"want_signature"`
			} `json:"tests"`
		} `json:"testGroups"`
	}
	readVectors(t, "acvp_sigGen.json.gz", &vectors)
	count := 0
	for _, group := range vectors.TestGroups {
		id := idOf(t, group.ParameterSet)
		for _, test := range group.Tests {
			count++
			name := fmt.Sprintf("tcId %d (%s, deterministic %v)", test.TcID, group.Interface, group.Deterministic)
			p := id.params()
			var key PrivateKey
			c := cursor(bytes.Clone(test.Sk))
			if len(test.Sk) != p.PrivateKeySize() || !key.fromBytes(p, &c) {
				t.Fatalf("%s: the private key does not read", name)
			}
			addRand := key.publicKey.seed
			if !group.Deterministic {
				addRand = test.AddRand
			}
			var signature []byte
			var err error
			switch {
			case group.Interface == "internal":
				signature, err = slhSignInternal(&key, test.Message, addRand)
				if parallel, parallelErr := slhSignInternalParallel(&key, test.Message, addRand); parallelErr != nil || !bytes.Equal(parallel, test.Want) {
					t.Errorf("%s: the parallel signature differs from NIST's (%v)", name, parallelErr)
				}
			case group.Interface == "external" && group.PreHash == "pure" && group.Deterministic:
				signature, err = SignDeterministic(&key, test.Message, test.Context)
			case group.Interface == "external" && group.PreHash == "pure":
				signature, err = key.doSign(test.Message, test.Context, addRand)
			default:
				t.Fatalf("%s: a group this copy does not keep (%s)", name, group.PreHash)
			}
			if err != nil || !bytes.Equal(signature, test.Want) {
				t.Errorf("%s: the signature differs from NIST's (%v)", name, err)
				continue
			}
			public := key.PublicKey()
			verified := slhVerifyInternal(&public, test.Message, signature)
			if group.Interface == "external" {
				verified = Verify(&public, test.Message, signature, test.Context)
			}
			if !verified {
				t.Errorf("%s: NIST's signature does not verify", name)
			}
		}
	}
	if count != 28 {
		t.Fatalf("%d sigGen vectors, want 28", count)
	}
}

func TestACVPSigVer(t *testing.T) {
	var vectors struct {
		TestGroups []struct {
			ParameterSet string `json:"parameterSet"`
			Interface    string `json:"signatureInterface"`
			PreHash      string `json:"preHash"`
			Tests        []struct {
				TcID      int      `json:"tcId"`
				Pk        hexBytes `json:"pk"`
				Message   hexBytes `json:"message"`
				Context   hexBytes `json:"context"`
				Signature hexBytes `json:"signature"`
				Want      bool     `json:"want_testPassed"`
			} `json:"tests"`
		} `json:"testGroups"`
	}
	readVectors(t, "acvp_verify.json.gz", &vectors)
	count, refused := 0, 0
	for _, group := range vectors.TestGroups {
		id := idOf(t, group.ParameterSet)
		for _, test := range group.Tests {
			count++
			public, err := NewPublicKey(id, test.Pk)
			if err != nil {
				t.Fatalf("tcId %d: the public key does not read: %v", test.TcID, err)
			}
			var got bool
			switch {
			case group.Interface == "internal":
				got = slhVerifyInternal(&public, test.Message, test.Signature)
			case group.Interface == "external" && group.PreHash == "pure":
				got = Verify(&public, test.Message, test.Signature, test.Context)
			default:
				t.Fatalf("tcId %d: a group this copy does not keep (%s)", test.TcID, group.PreHash)
			}
			if got != test.Want {
				t.Errorf("tcId %d (%s): verified %v, NIST says %v", test.TcID, group.Interface, got, test.Want)
			}
			if !test.Want {
				refused++
			}
		}
	}
	if count != 28 || refused == 0 {
		t.Fatalf("%d sigVer vectors, %d of them invalid signatures; want 28, some invalid", count, refused)
	}
}
