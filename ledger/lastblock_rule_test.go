package ledger

import (
	"testing"

	"github.com/eval-apply-labs/go-ledger/signing"
)

// A governance certificate names the last block that may carry it, and its votes sign that block: a
// certificate is valid in a block up to it and void after, and the same votes under another last block
// do not verify. So votes that were signed and never submitted lapse on their own.
func TestGovernanceCertificatesLapseAfterTheirLastBlock(t *testing.T) {
	chain, state := requestFixture()
	validators := chain.ValidatorRule.SetFor(state)
	lastBlockID := state.Height + 3

	proposed := parametersCosting(rational("0.5"))
	change := ParameterChange{NewParameters: proposed, PreviousParametersDigest: state.Parameters.Digest(), Sequence: state.GovernanceSequence, LastBlockID: lastBlockID}
	for _, name := range []string{"bank-a", "bank-b"} {
		vote, _ := SignParameterVote(testSigner(name), name, change)
		change.Votes = append(change.Votes, vote)
	}
	action := votedAction(Reassignment{Name: "alice", Freeze: true, Sequence: state.GovernanceSequence, LastBlockID: lastBlockID}, "bank-a", "bank-b")

	for height := state.Height + 1; height <= lastBlockID+1; height++ {
		previous := state
		previous.Height = height - 1 // the state the block at height builds on
		wantValid := height <= lastBlockID
		if valid := change.Valid(signing.NetworkScheme(), chain.NetworkID, validators, previous); valid != wantValid {
			t.Errorf("a parameter change up to block %d, in block %d: valid %v, want %v", lastBlockID, height, valid, wantValid)
		}
		if valid := action.Valid(signing.NetworkScheme(), chain.NetworkID, validators, previous); valid != wantValid {
			t.Errorf("a ⅔ name action up to block %d, in block %d: valid %v, want %v", lastBlockID, height, valid, wantValid)
		}
	}

	// The votes sign the last block: the same votes do not carry over to a later one.
	extendedChange, extendedAction := change, *action
	extendedChange.LastBlockID, extendedAction.LastBlockID = lastBlockID+1000, lastBlockID+1000
	if extendedChange.Valid(signing.NetworkScheme(), chain.NetworkID, validators, state) || extendedAction.Valid(signing.NetworkScheme(), chain.NetworkID, validators, state) {
		t.Error("votes signed for one last block verified under a later one")
	}

	// A block past the last block that carries the certificate is refused, and a proposer leaves it out.
	late := state
	late.Height = lastBlockID
	block := ProposeBlock(chain, late, zeroHash, zeroHash, BlockContent{ParameterChange: &change})
	if block.Content.ParameterChange != nil {
		t.Error("a proposer carried a parameter change past its last block")
	}
	block.Content.ParameterChange = &change
	if _, err := ApplyBlock(chain, late, zeroHash, block); err == nil {
		t.Error("a block past a parameter change's last block applied with it")
	}
}
