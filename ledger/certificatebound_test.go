package ledger

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/eval-apply-labs/go-ledger/consensus"
	"github.com/eval-apply-labs/go-ledger/signing"
)

// The derived bounds give the values the network had with the schemes before: 1 and 2 MiB for
// ML-DSA-65 alone, and for the composite of ML-DSA-65 and Ed25519; and 6 and 8 MiB for the composite of
// three, the network's.
func TestTheBoundsFollowTheSignatureSize(t *testing.T) {
	for _, scheme := range []struct {
		name                             string
		signatureLength, publicKeyLength int64
		wantMessage, wantProposal        int64
	}{
		{"ML-DSA-65", 4412, 2604, 1 << 20, 2 << 20},
		{"ML-DSA-65+Ed25519", 4500, 2648, 1 << 20, 2 << 20},
		{"ML-DSA-65+Ed25519+SLH-DSA-SHAKE-128f", 27284, 2688, 6 << 20, 8 << 20},
	} {
		message := maxMessageBytesLimitFor(scheme.signatureLength, scheme.publicKeyLength)
		proposal := maxProposalBytesFor(scheme.signatureLength, message)
		if message != scheme.wantMessage || proposal != scheme.wantProposal {
			t.Errorf("%s: the bounds are %d and %d bytes, want %d and %d", scheme.name, message, proposal, scheme.wantMessage, scheme.wantProposal)
		}
	}
	if network := signing.NetworkScheme(); signatureBase64Length() != 27284 || publicKeyBase64Length() != 2688 ||
		MaxMessageBytesLimit != 6<<20 || MaxProposalBytes != 8<<20 {
		t.Errorf("the network's scheme, %s, gives the bounds %d and %d bytes, want 6 and 8 MiB", network.Name(), MaxMessageBytesLimit, MaxProposalBytes)
	}
}

// The largest messages the bounds are sized for fit them, each built at its largest: every name of 32
// bytes, every key and signature of the network's sizes, every 32-byte hash 0xff (four characters a
// byte in JSON), every number at its longest. A ⅔ name action with a vote from each of
// CertificateCapacity validators, its new key, the key's signature and every field set, fits
// MaxMessageBytesLimit, and so does a parameter change with as many votes. A proposal whose block holds
// a full content budget of the largest payments, maxEvidencePerBlock items of vote evidence and that
// name action fits MaxProposalBytes.
func TestTheBoundsFitACertificateOfCertificateCapacity(t *testing.T) {
	scheme := signing.NetworkScheme()
	signature := base64.StdEncoding.EncodeToString(make([]byte, scheme.SignatureSize()))
	key := base64.StdEncoding.EncodeToString(make([]byte, scheme.PublicKeySize()))
	name := func(i int) string { return fmt.Sprintf("%032d", i) }
	var hash [32]byte
	for i := range hash {
		hash[i] = 0xff
	}

	action := Reassignment{Name: name(0), PreviousAmount: rational("999999999999999999.99999999"),
		NewAmount: rational("999999999999999999.99999999"), NewKey: key, NewKeySignature: signature, Bank: name(1),
		Freeze: true, Unfreeze: true, Sequence: math.MaxInt64, LastBlockID: math.MaxInt64}
	parameterChange := ParameterChange{NewParameters: DefaultParameters(), PreviousParametersDigest: hash,
		Sequence: math.MaxInt64, LastBlockID: math.MaxInt64}
	for i := range CertificateCapacity {
		action.Votes = append(action.Votes, ReassignmentVote{Validator: name(i), Signature: signature})
		parameterChange.Votes = append(parameterChange.Votes, ParameterVote{Validator: name(i), Signature: signature})
	}
	for what, message := range map[string]any{"the name action": action, "the parameter change": parameterChange} {
		if size := int64(serializedSize(message)); size > MaxMessageBytesLimit {
			t.Errorf("%s with %d votes is %d bytes, over MaxMessageBytesLimit, %d", what, CertificateCapacity, size, MaxMessageBytesLimit)
		} else {
			t.Logf("%s with %d votes: %d of %d bytes", what, CertificateCapacity, size, MaxMessageBytesLimit)
		}
	}

	block := Block{Height: math.MaxInt64, PreviousBlockHash: hash, ValidatorsHash: hash, NextValidatorsHash: hash, Nonce: hash, StateDigest: hash}
	payment := Payment{From: name(2), To: name(3), Amount: rational("999999999999999999.99999999"), Comment: strings.Repeat("<", 280),
		BlockID: math.MaxInt64, PreviousStateDigest: strings.Repeat("ab", 32), Signature: signature}
	for contentBytes := 0; contentBytes+serializedSize(payment) <= maxBlockContentBytes; contentBytes += serializedSize(payment) {
		block.Content.Payments = append(block.Content.Payments, payment)
	}
	vote := consensus.Vote{Height: math.MaxInt64, Round: math.MaxInt32, Type: consensus.Precommit, BlockHash: hash, Validator: name(4), Signature: signature}
	for range maxEvidencePerBlock {
		block.Content.VoteEvidence = append(block.Content.VoteEvidence, consensus.VoteEvidence{Name: name(4), First: vote, Second: vote})
	}
	block.Content.Reassignment = &action
	proposal := struct { // the shape of node.ProposalMessage
		Proposal consensus.SignedProposal
		Block    Block
	}{consensus.SignedProposal{Height: math.MaxInt64, Round: math.MaxInt32, ValidRound: math.MaxInt32, BlockHash: hash, Proposer: name(5), Signature: signature}, block}
	serialized, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(serialized)) > MaxProposalBytes {
		t.Errorf("the largest proposal, %d payments, %d evidence and the name action, is %d bytes, over MaxProposalBytes, %d",
			len(block.Content.Payments), len(block.Content.VoteEvidence), len(serialized), MaxProposalBytes)
	} else {
		t.Logf("the largest proposal, %d payments, %d evidence and the name action: %d of %d bytes",
			len(block.Content.Payments), len(block.Content.VoteEvidence), len(serialized), MaxProposalBytes)
	}
}
