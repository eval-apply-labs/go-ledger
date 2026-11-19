package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The wallet records a payment's block before it signs the payment, or signs nothing: with a state
// file it cannot write, it names no block, and a restart never names a block twice.
func TestPaymentBlockIsOnDiskBeforeItIsNamed(t *testing.T) {
	folder := t.TempDir()
	wallet := &Wallet{statePath: filepath.Join(folder, "wallet.json.state"), lookahead: 2, saved: walletState{NetworkName: "testnet"}}
	first, err := wallet.nextPaymentBlockID(10)
	if err != nil {
		t.Fatal(err)
	}
	reread, err := readWalletState(wallet.statePath, "testnet")
	if err != nil || reread.LastPaymentBlockID != first {
		t.Fatalf("after naming block %d the state file holds %d (%v)", first, reread.LastPaymentBlockID, err)
	}
	if os.Getuid() == 0 {
		t.Skip("root writes into a read-only folder")
	}
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(folder, 0o700)
	if blockID, err := wallet.nextPaymentBlockID(10); err == nil {
		t.Errorf("with a state file it cannot write, the wallet named block %d", blockID)
	}
	if reread, _ := readWalletState(wallet.statePath, "testnet"); reread.LastPaymentBlockID != first {
		t.Errorf("the state file holds block %d after a failed write, want %d as before", reread.LastPaymentBlockID, first)
	}
}

// A state file that is there and does not read stops the wallet, never starts it afresh: an empty one,
// as a crash in the middle of a write used to leave, would reset the payment counter.
func TestAStateFileThatDoesNotReadIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "wallet.json.state")
	if state, err := readWalletState(path, "testnet"); err != nil || state.LastPaymentBlockID != 0 {
		t.Fatalf("without a state file the wallet starts afresh: got %+v, %v", state, err)
	}
	for _, content := range []string{"", `{"networkName":"testnet","lastPaymentBlockID":`} {
		os.WriteFile(path, []byte(content), 0o600)
		if _, err := readWalletState(path, "testnet"); err == nil || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("a state file holding %q was read: %v", content, err)
		}
	}
	os.WriteFile(path, []byte(`{"networkName":"other","lastPaymentBlockID":9}`), 0o600)
	if state, err := readWalletState(path, "testnet"); err != nil || state.LastPaymentBlockID != 0 {
		t.Errorf("another network's state file: got %+v, %v, want a fresh start", state, err)
	}
}

// A vote's last block is the change delay past the height in progress when the form leaves it blank,
// or the block typed, which the other validators type so that every vote names the same one; a block
// already past is refused.
func TestDraftsNameTheTypedLastBlock(t *testing.T) {
	testNode := newGovernanceNode(t)
	wallet := newTestWallet(t, testNode.baseURL)
	checkpoint := verified(t, wallet)
	height := checkpoint.State.Height + 1
	for typed, want := range map[string]int64{"": height + checkpoint.State.Parameters.ChangeDelayBlocks, " 500000 ": 500000} {
		draft, err := wallet.DraftParameters(checkpoint, parameterForm{TransactionCost: "0.2", LastBlockID: typed})
		if err != nil {
			t.Fatalf("last block %q: %v", typed, err)
		}
		if !strings.Contains(draft.Certificate, fmt.Sprintf(`"LastBlockID":%d,`, want)) || draft.Facts[len(draft.Facts)-1] != lastBlockFact(want) {
			t.Errorf("last block %q: the draft %s with facts %v does not name block %d", typed, draft.Certificate, draft.Facts, want)
		}
	}
	for _, typed := range []string{"0", "x", "-3"} {
		if _, err := wallet.DraftParameters(checkpoint, parameterForm{TransactionCost: "0.2", LastBlockID: typed}); err == nil {
			t.Errorf("a draft with the last block %q was made", typed)
		}
	}
}
