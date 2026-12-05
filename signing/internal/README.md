# Copied code: SLH-DSA and Keccak, from Cloudflare's circl

The network's third signature scheme, SLH-DSA-SHAKE-128f (FIPS 205), is code copied into this
repository, not imported: the two folders here hold it, and nothing outside them names it but
`signing/slhdsa.go`. The project has no third-party dependencies, so the code is ours to read, to build
offline and to keep. And it uses nothing from Go's crypto packages, where the network's other two
schemes, ML-DSA-65 and Ed25519, both live: a flaw there does not reach it.

## Where it comes from, and its licence

- **Upstream:** [github.com/cloudflare/circl](https://github.com/cloudflare/circl), commit
  `31be93db4772d9482a06c44eb2ed134fdacd2a2b` (2026-11-16): `sign/slhdsa` and `internal/sha3`.
- **Authors:** `sign/slhdsa` is Cloudflare's. `internal/sha3` is The Go Authors' Keccak from
  `golang.org/x/crypto/sha3`, as circl copied it; it is not the SHA-3 in Go's standard library today,
  which was rewritten inside Go's crypto module.
- **Licence:** BSD 3-Clause, Copyright (c) 2019 Cloudflare and Copyright (c) 2009 The Go Authors.
  `LICENSE` in each folder is circl's licence file, unchanged, which carries both. The files that
  carried a copyright header upstream carry it here. The project is AGPL-3.0 (`LICENSE` at the root);
  BSD 3-Clause code may be part of it, with its notices kept.
- **Test vectors:** NIST's ACVP vectors for SLH-DSA (ACVP-Server v1.1.0.38,
  `gen-val/json-files/SLH-DSA-{keyGen,sigGen,sigVer}-FIPS205`), as circl keeps them, and the Keccak
  team's ShortMsgKATs for SHAKE256, as `golang.org/x/crypto/sha3` and circl keep them.

## What changed

Five files of `slhdsa/`, the algorithms of FIPS 205 sections 5 to 9, are upstream's, byte for byte:
`fors.go`, `hypertree.go`, `internal.go`, `wotsp.go` and `xmss.go`. So are `keccak/keccakf.go`, the
permutation, and `keccak/rc.go`, its round constants, but for the package name and, in `keccakf.go`, a
`//go:norace` line (below). The rest is trimmed to SLH-DSA-SHAKE-128f, pure signatures:

| File | Change from upstream |
|---|---|
| `slhdsa/params.go` | One parameter set, SHAKE-128f, of the twelve. The SHA2 sets' hashes (SHA-256, SHA-512, HMAC, MGF1, from Go's crypto packages) and `IDByName` are gone; `SignatureSize`, `PublicKeySize` and `SeedSize` are added. |
| `slhdsa/address.go` | Only the SHAKE sets' 32-byte address; the SHA2 sets' 22-byte compressed one is gone. The offset field stays, always 10, so the setters read as upstream's do. |
| `slhdsa/state.go` | SHAKE256 everywhere; the SHA2 hashers and their padding, and the unused `SumIdempotent`, are gone. |
| `slhdsa/keys.go` | The `cryptobyte` and `conv` marshalling (`golang.org/x/crypto`, circl's internals) and the `crypto.Signer` and `Equal` methods are gone; `Bytes`, `NewPublicKey` and `NewKeyFromSeeds` are added. |
| `slhdsa/slhdsa.go` | Pre-hashing (upstream's `message.go`), randomized signing and `crypto.Signer` are gone; pure M' is `getMsgPrime`. `GenerateKey` takes no randomness of its own: upstream falls back to `crypto/rand`. Signing calls `slhSignInternalParallel` rather than `slhSignInternal`. |
| `slhdsa/parallel.go` | Not upstream's: `slhSignInternal` with its work spread over goroutines (below). |
| `keccak/sponge.go` | Upstream's `sha3.go`, without the fixed-length SHA-3 hashes, `Sum`, `Clone` and the 12-round TurboSHAKE switch. |
| `keccak/shake.go` | SHAKE256 only: no SHAKE128, TurboSHAKE or cSHAKE. |
| `keccak/xor.go` | Upstream's portable path (`xor.go`, `xor_generic.go`) on every platform. `xor_unaligned.go`, which reads through `unsafe` on amd64, 386 and ppc64le, and the s390x assembly are not copied. |

Not copied: upstream's `scheme.go` (circl's `sign.Scheme` wrapper), `hashes.go`, `doc.go`, and the tests
but the ACVP harness, which `slhdsa/acvp_test.go` rewrites without circl's test helpers.

## Signing in parallel

`slhdsa/parallel.go` is the one file of algorithm code here that is ours, adapted from upstream's
`slhSignInternal`, `forsSign`, `htSign`, `xmssSign` and `xmssPkFromSig`, which stay as upstream wrote
them. A signature is about a hundred thousand hashes, and most of them do not depend on what is
signed once the message's digest has chosen the trees: the 33 FORS trees and the 22 hypertree layers
each get a goroutine of their own, with their own hash state, and a layer's WOTS+ key waits only for
what it signs, the FORS public key or the root of the layer below's tree. Upstream computes each
layer's root from the layer's finished signature, which would chain the 22 layers one after another;
here each layer computes its root from its own leaf and authentication path, the same root for about
three per cent more hashes. The signature is upstream's, byte for byte.

Measured on one machine (SLH-DSA alone, `BenchmarkSignSequential` and `BenchmarkSignParallel`): about
68 ms sequentially on any number of cores; in parallel, 71 ms on one, 23 ms on four, 13 to 15 ms on
eight and 9 to 10 ms on sixteen.

So the two folders import `bytes`, `encoding/binary`, `errors` and `io`, and each other: no package of
Go's crypto, no `unsafe`, nothing outside the standard library.

## The race detector

Every function in `keccak/` is marked `//go:norace`: the race detector ignores its memory accesses, as
the Go compiler documents the directive. The tests run under the race detector, as the CI does, and an
SLH-DSA signature runs the permutation about a hundred thousand times: checked, each signature took
1.7 s rather than 74 ms, and the suite did not finish. Marked, it takes about 0.11 s. Nothing is lost
that the detector could find: a Keccak state is one hash's own and never shared between goroutines.
The SLH-DSA code that calls it is still checked; marking it too saved little more (0.095 s).

## How it is checked

- `slhdsa/acvp_test.go` runs every NIST vector for SLH-DSA-SHAKE-128f but the pre-hashed ones: 10 key
  generations, 28 signatures (pure and internal, deterministic and randomized) and 28 verifications,
  some of them of signatures NIST marks invalid. `slhdsa/testdata/acvp_*.json.gz` hold them: upstream's
  38 MB of vectors filtered to this parameter set, each test's expected result merged in beside its
  prompt as `want_<field>`, by a short program that reads upstream's `testdata` and keeps the groups
  whose `parameterSet` is `SLH-DSA-SHAKE-128f` and whose `preHash` is not `preHash`.
- `slhdsa/parallel_test.go` checks the parallel signature against upstream's sequential one, byte for
  byte, over four keys and messages of 0, a few and over 4096 bytes, deterministic and randomized, and
  on one thread; `TestACVPSigGen` checks both against NIST's signatures. The tests run under the race
  detector too, which checks that the goroutines write only their own bytes.
- `keccak/keccak_test.go` runs the 256 SHAKE256 vectors, and checks the copy against the standard
  library's SHAKE256, which only the test calls, for messages around the rate, written and read whole
  and in pieces.
- `signing/slhdsa_test.go` and `signing/composite_test.go` check the component and its place in the
  composite.

## Keeping it up to date

The copy does not follow upstream by itself. To take a later circl, diff its `sign/slhdsa` and
`internal/sha3` against the commit above: the verbatim files compare directly, and the table says what
to keep out of the others. A change to the functions `parallel.go` is adapted from is a change to make
there too. Then run the tests above.
