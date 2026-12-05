package slhdsa

import "sync"

// This file is not upstream's: it is slhSignInternal (internal.go) with its work spread over
// goroutines, adapted from upstream's slhSignInternal, forsSign (fors.go), htSign (hypertree.go),
// xmssSign and xmssPkFromSig (xmss.go), under the same licence (LICENSE). Those stay as upstream wrote
// them, and TestParallelSigningIsSequentialSigning checks this file against them.
//
// Most of a signature's work does not depend on what is signed, once the message's digest has chosen
// the trees: the authentication paths of the k FORS trees, and those of the d hypertree layers' XMSS
// trees, and the roots of those XMSS trees. Each FORS tree and each hypertree layer is computed on a
// goroutine of its own, with its own hash state, stack and address, by upstream's forsSkGen,
// forsNodeIter, xmssNodeIter and wotsPkGen. What a layer's WOTS+ key signs is the only thing it waits
// for: the FORS public key for the bottom layer, the root of the layer below's tree for the others.
//
// Upstream's htSign computes the root of each layer's tree, but the top one, from the layer's signature
// once it is written (xmssPkFromSig), so the d layers' WOTS+ signatures and roots follow each other, and
// that chain, about a seventh of a signature's hashes, would take as long on any number of cores as it
// does on one. Here each layer computes its tree's root from its leaf's WOTS+ public key, which it
// computes as xmssNodeIter computes every other leaf, and its authentication path: the same root, the
// tree's, for about three per cent more hashes in all.
//
// Each goroutine writes only its own bytes of the signature, and its root before it is read.

// slhSignInternalParallel returns what slhSignInternal returns, byte for byte.
//
// See FIPS 205 -- Section 9.2 -- Algorithm 19.
func slhSignInternalParallel(sk *PrivateKey, message, addRand []byte) ([]byte, error) {
	p := sk.ID.params()
	sigBytes := make([]byte, p.SignatureSize())

	var sig signature
	curSig := cursor(sigBytes)
	if !sig.fromBytes(p, &curSig) {
		return nil, ErrSigParse
	}

	p.PRFMsg(sig.rnd, sk.prfKey, addRand, message)
	digest := make([]byte, p.m)
	p.HashMsg(digest, sig.rnd, message, &sk.publicKey)

	md, idxTree, idxLeaf := p.parseMsg(digest)
	addr := p.NewAddress()
	addr.SetTreeAddress(idxTree)
	addr.SetTypeAndClear(addressForsTree)
	addr.SetKeyPairAddress(idxLeaf)

	// signed[j] is what layer j's WOTS+ key signs, and ready[j] is closed once it is written.
	signed := make([][]byte, p.d)
	ready := make([]chan struct{}, p.d)
	for j := range p.d {
		signed[j] = make([]byte, p.n)
		ready[j] = make(chan struct{})
	}

	var forsTrees, layers sync.WaitGroup
	p.forsSignParallel(&forsTrees, sk, sig.forsSig, md, addr)
	p.htSignParallel(&layers, sk, sig.htSig, idxTree, idxLeaf, signed, ready)

	s := p.NewStatePub(sk.publicKey.seed)
	defer s.Clear()

	forsTrees.Wait()
	copy(signed[0], s.forsPkFromSig(sig.forsSig, md, addr))
	close(ready[0])
	layers.Wait()

	return sigBytes, nil
}

// forsSignParallel writes the FORS signature, as forsSign does, each of the k trees on a goroutine of
// its own, which marks itself done in trees when its part of sig is written.
//
// See FIPS 205 -- Section 8.3 -- Algorithm 16.
func (p *params) forsSignParallel(
	trees *sync.WaitGroup, sk *PrivateKey, sig forsSignature, digest []byte, addr address,
) {
	in, bits, total := 0, uint32(0), uint32(0)
	maskA := (uint32(1) << p.a) - 1

	for i := range p.k {
		for bits < p.a {
			total = (total << 8) + uint32(digest[in])
			in++
			bits += 8
		}

		bits -= p.a
		indicesI := (total >> bits) & maskA
		treeIdx := (i << p.a) + indicesI
		treeAddr := p.NewAddress()
		treeAddr.Set(addr)

		trees.Go(func() {
			s := p.NewStatePriv(sk.seed, sk.publicKey.seed)
			defer s.Clear()
			stack := s.NewStack(s.a - 1)
			defer stack.Clear()

			forsSk := s.forsSkGen(treeAddr, treeIdx)
			copy(sig[i].sk, forsSk)

			for j := range s.a {
				shift := (indicesI >> j) ^ 1
				s.forsNodeIter(stack, sig[i].auth[j], (i<<(s.a-j))+shift, j, treeAddr)
			}
		})
	}
}

// htSignParallel writes the hypertree signature, as htSign does, each of the d layers on a goroutine
// of its own, which marks itself done in layers when its XMSS signature is written. Layer j writes the
// root of its tree to signed[j+1] and closes ready[j+1], but the top layer, whose root is the public
// key's; it signs signed[j] once ready[j] is closed.
//
// See FIPS 205 -- Section 6.2 -- Algorithm 10, and Section 7.1 -- Algorithm 12.
func (p *params) htSignParallel(
	layers *sync.WaitGroup, sk *PrivateKey, sig hyperTreeSignature, idxTree [3]uint32, idxLeaf uint32,
	signed [][]byte, ready []chan struct{},
) {
	for j := range p.d {
		if j > 0 {
			idxLeaf = nextIndex(&idxTree, p.hPrime)
		}
		addr := p.NewAddress()
		addr.SetLayerAddress(j)
		addr.SetTreeAddress(idxTree)
		idx := idxLeaf

		layers.Go(func() {
			s := p.NewStatePriv(sk.seed, sk.publicKey.seed)
			defer s.Clear()
			stack := s.NewStack(s.hPrime - 1)
			defer stack.Clear()

			// The authentication path, as xmssSign computes it.
			authPath := cursor(sig[j].authPath)
			for h := range s.hPrime {
				k := (idx >> h) ^ 1
				s.xmssNodeIter(stack, authPath.Next(s.n), k, h, addr)
			}

			if j+1 < s.d {
				addr.SetTypeAndClear(addressWotsHash)
				addr.SetKeyPairAddress(idx)
				s.xmssRootFromLeaf(signed[j+1], s.wotsPkGen(addr), sig[j].authPath, idx, addr)
				close(ready[j+1])
			}

			// The WOTS+ signature, as xmssSign ends.
			<-ready[j]
			addr.SetTypeAndClear(addressWotsHash)
			addr.SetKeyPairAddress(idx)
			s.wotsSign(sig[j].wotsSig, signed[j], addr)
		})
	}
}

// xmssRootFromLeaf writes to out the root of the XMSS tree whose leaf idx is leaf and whose
// authentication path is authPath: the climb that ends xmssPkFromSig, from a leaf computed rather than
// read from a signature.
//
// See FIPS 205 -- Section 6.3 -- Algorithm 11, from its node[0] on.
func (s *state) xmssRootFromLeaf(out, leaf, authPath []byte, idx uint32, addr address) {
	node := leaf
	treeIdx := idx
	s.H.address.Set(addr)
	s.H.address.SetTypeAndClear(addressTree)

	path := cursor(authPath)
	for k := range s.hPrime {
		if (idx>>k)&0x1 == 0 {
			treeIdx = treeIdx >> 1
			s.H.SetMsgs(node, path.Next(s.n))
		} else {
			treeIdx = (treeIdx - 1) >> 1
			s.H.SetMsgs(path.Next(s.n), node)
		}

		s.H.address.SetTreeHeight(k + 1)
		s.H.address.SetTreeIndex(treeIdx)
		node = s.H.Final()
	}

	copy(out, node)
}
