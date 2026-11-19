package ledger

import (
	"strconv"

	"github.com/eval-apply-labs/go-ledger/consensus"
	"github.com/eval-apply-labs/go-ledger/signing"
)

// ParameterVote is one validator's signed approval of a proposed parameter change (its signature is
// over the change's shared (NewParameters, PreviousParametersDigest, Sequence, LastBlockID)).
type ParameterVote struct {
	Validator string // the validator's name; the validator set holds the key that verifies it
	Signature string // over the (NewParameters, PreviousParametersDigest, Sequence) preimage, domain "parameter-vote"
}

// ParameterChange is a proposed amendment to the ledger parameters, ratified by a > ⅔ stake quorum
// of the CURRENT validators — the same threshold as block finality, so a minority (≤ ⅓) can neither
// force a change nor ratify two conflicting ones. It is bound to the parameters it amends
// (PreviousParametersDigest) AND to the committed governance Sequence: it applies only while both
// still match, and applying it bumps the sequence, so a ratified certificate is single-use and cannot
// be replayed after the parameters cycle back to a previous value. It also names the last block that may
// carry it (LastBlockID), which every vote signs: votes are gathered by hand, and a set that was signed
// and then never submitted would otherwise stay valid, in whoever's hands hold it, until some other
// governance action moved the sequence on. The bundle of signatures IS the proof (like a Commit
// certificate): any node verifies and applies it the same way.
type ParameterChange struct {
	NewParameters            LedgerParameters
	PreviousParametersDigest [32]byte
	Sequence                 int64 // the governance sequence this change amends (single-use guard)
	LastBlockID              int64 // the height of the last block that may carry it: after it, the votes are void
	Votes                    []ParameterVote
}

func parameterVoteFields(newParameters LedgerParameters, previousParametersDigest [32]byte, sequence, lastBlockID int64) [][]byte {
	return append(newParameters.fields(),
		previousParametersDigest[:],
		[]byte(strconv.FormatInt(sequence, 10)),
		[]byte(strconv.FormatInt(lastBlockID, 10)))
}

// VerifyParameterVote reports whether `vote` is a valid signature by publicKey, the key the caller holds
// for vote.Validator, approving change, by every field of it but its votes — used to check votes as they
// are gathered into a certificate.
func VerifyParameterVote(scheme signing.Scheme, networkID, publicKey string, change ParameterChange, vote ParameterVote) bool {
	return signing.VerifyBase64(scheme, networkID, publicKey, signing.DomainParameterVote, vote.Signature,
		parameterVoteFields(change.NewParameters, change.PreviousParametersDigest, change.Sequence, change.LastBlockID)...)
}

// SignParameterVote is the approval, by the validator named validatorName whose key signer holds, of
// change: its NewParameters replacing the parameters that hash to its PreviousParametersDigest, at its
// governance Sequence, in a block up to its LastBlockID.
func SignParameterVote(signer signing.Signer, validatorName string, change ParameterChange) (ParameterVote, error) {
	signature, err := signer.SignBase64(signing.DomainParameterVote,
		parameterVoteFields(change.NewParameters, change.PreviousParametersDigest, change.Sequence, change.LastBlockID)...)
	if err != nil {
		return ParameterVote{}, err
	}
	return ParameterVote{Validator: validatorName, Signature: signature}, nil
}

// Valid reports whether the change is ratified against previousState, the pre-block state: it amends
// exactly its parameters (digest match) at exactly its governance sequence (single-use replay guard),
// the block built on it is not past the change's LastBlockID, the new parameters pass Acceptable for the current validator count (every bound LedgerParameters
// lists, the timing coupling among them), and the votes make a > ⅔ certificate of the current set
// (consensus.CertificateTally): each from a distinct current validator, signing under the key the set
// holds for its name exactly these (NewParameters, PreviousParametersDigest, Sequence, LastBlockID), with combined
// power meeting the quorum. One bad vote makes the whole change invalid.
func (parameterChange ParameterChange) Valid(scheme signing.Scheme, networkID string, validators *consensus.ValidatorSet, previousState LedgerState) bool {
	if validators == nil || parameterChange.Sequence != previousState.GovernanceSequence || parameterChange.PreviousParametersDigest != previousState.Parameters.Digest() {
		return false
	}
	if previousState.Height+1 > parameterChange.LastBlockID {
		return false // its last block has passed: the votes are void
	}
	if !parameterChange.NewParameters.Acceptable(len(validators.Validators())) {
		return false // a parameter outside its bounds, or a step timeout too short for the fan-out
	}
	tally := consensus.NewCertificateTally(validators)
	for _, vote := range parameterChange.Votes {
		if !tally.Add(vote.Validator, func(publicKey string) bool {
			return VerifyParameterVote(scheme, networkID, publicKey, parameterChange, vote)
		}) {
			return false // a name outside the set, one counted twice, or a signature that does not verify
		}
	}
	return tally.Reached()
}
