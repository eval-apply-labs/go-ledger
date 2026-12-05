package signing

// networkScheme is the network's signature scheme: the composite of ML-DSA-65 (mldsa65.go), Ed25519
// (ed25519.go) and SLH-DSA-SHAKE-128f (slhdsa.go). Every key holds a key of each, and every signature
// needs a signature by each, so a forger must break all three. Each rests on other mathematics:
// ML-DSA-65 on lattices, and it holds against a quantum computer; Ed25519 on elliptic curves, with
// decades of study behind them; SLH-DSA on a hash alone, which the ledger trusts anyway. And the third
// is not Go's code: a flaw in Go's crypto packages, where the first two live, does not reach it.
var networkScheme = newComposite(mldsa65{}, ed25519Scheme{}, slhdsaShake128f{})

// NetworkScheme is the network's signature scheme, and the one place that chooses it. Every node must
// verify exactly as every other does, so the scheme is fixed at genesis: to change it, change this
// line or replace the files that implement Scheme, then start a new network (README, Cryptographic
// agility).
func NetworkScheme() Scheme { return networkScheme }
