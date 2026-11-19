package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eval-apply-labs/go-ledger/consensus"
	"github.com/eval-apply-labs/go-ledger/ledger"
	"github.com/eval-apply-labs/go-ledger/node"
	"github.com/eval-apply-labs/go-ledger/signing"
)

// Wallet holds the user's key locally and talks to a node over HTTP. It never sends the private
// key anywhere -- it signs payments locally and submits only the signed payment.
type Wallet struct {
	privateKey  []byte // the private key; the wallet signs with it for the pinned network id (see signer)
	publicKey   string // the key the private key derives, in base64; or the bank's key, whose signer signs
	networkName string // the -network flag: the network id the wallet pins must start with it and "/"
	nodeURL     string
	lookahead   int64 // how many blocks ahead a payment names, so it reaches the proposer in time
	client      *http.Client

	// A bank's wallet whose key is in the signer program (spec §2.7) has no privateKey: it signs through
	// the signer that signerSettings name, as their client, with signerSecret, that client's secret.
	signerSettings signerSettings
	signerSecret   []byte

	// saved is what <keyfile>.state keeps across restarts (walletState), written at statePath. Guarded
	// by mutex (handlers run concurrently).
	statePath string
	mutex     sync.Mutex
	saved     walletState

	// heightSeen is the last height accepted from the node, at heightSeenAt (see height). Guarded by mutex.
	heightSeen   int64
	heightSeenAt time.Time

	// chainHeight is the network's newest committed height as far as the wallet knows, first seen at
	// chainHeightSince (checkOtherBanks). Kept in memory only. Guarded by mutex.
	chainHeight      int64
	chainHeightSince time.Time

	// networkID and pinned are what the wallet believes, kept in pinPath (trust.go): the network id it
	// signs and verifies for, and the validator set whose signatures count. They are empty until the
	// first use pins them. networkSigner signs with the wallet's key for networkID, built once (see
	// signer). Guarded by mutex.
	pinPath       string
	networkID     string
	pinned        *consensus.ValidatorSet
	networkSigner signing.Signer

	// newestCheckpoint is the newest state the wallet verified (verifyUnderPin), and newestSource where
	// it came from: "node", or "file" for a checkpoint the user loaded (LoadCarriedCheckpoint). It
	// stands in for the node's state when the node serves an older one, and, from a file, when the
	// node's checkpoint can't be read (newestVerifiedState). Kept in memory only. Guarded by mutex.
	newestCheckpoint *node.Checkpoint
	newestSource     string

	// lastSaved is the payment SavePayment saved last, which GET /send shows, so a reload of that page
	// signs nothing (post, redirect, get). Kept in memory only. Guarded by mutex.
	lastSaved *savedPayment
}

// blockSlack bounds how far a payment's block may run past height + lookahead (a burst of payments
// gets one block each), and how far a reported height may outrun the last one accepted, beyond one
// block per millisecond since then.
const blockSlack = 32

// LoadOrCreateWallet loads the key from keyfile (asking for its passphrase if it is sealed — see
// keyfile.go), or generates and saves a new one if the file is absent, for the network named
// networkName, and what it pinned for that network, if anything. A lookahead below 1 is 3. One above
// node.MaxBlockIDLookahead - blockSlack is refused: a node takes a payment, an update or a freeze only
// up to node.MaxBlockIDLookahead blocks past its height, and a burst of payments runs up to blockSlack
// blocks past the lookahead.
func LoadOrCreateWallet(keyfile, networkName, nodeURL string, lookahead int64) (*Wallet, error) {
	return loadWallet(keyfile, networkName, nodeURL, lookahead, signerSettings{})
}

// signerSettings name the signer program that holds a bank's key, for a bank's wallet that signs through
// it (spec §2.7): the -signer-url, -signer-client and -signer-secret-file flags. All empty for a wallet
// that holds its own key.
type signerSettings struct {
	url        string // where the signer listens, such as http://172.28.71.254:7000
	client     string // the client name the signer's config gives this wallet, such as desk or admin
	secretFile string // that client's secret, as keygen -secret prints it
}

// loadWallet is LoadOrCreateWallet for any wallet. With settings that name a signer, the wallet is a
// bank's whose key is in that signer: keyfile holds the bank's public key only (readSignerClient).
func loadWallet(keyfile, networkName, nodeURL string, lookahead int64, settings signerSettings) (*Wallet, error) {
	if lookahead < 1 {
		lookahead = 3
	}
	if lookahead > node.MaxBlockIDLookahead-blockSlack {
		return nil, fmt.Errorf("a lookahead of %d blocks is too far: at most %d, so that a burst of payments, up to %d blocks further, stays inside the node's %d-block window",
			lookahead, node.MaxBlockIDLookahead-blockSlack, blockSlack, node.MaxBlockIDLookahead)
	}
	var publicKey, privateKey, signerSecret []byte
	var err error
	if settings == (signerSettings{}) {
		publicKey, privateKey, err = loadOrCreateKey(keyfile)
	} else {
		publicKey, signerSecret, err = readSignerClient(keyfile, settings)
	}
	if err != nil {
		return nil, err
	}
	statePath := keyfile + ".state"
	saved, err := readWalletState(statePath, networkName)
	if err != nil {
		return nil, err
	}
	pinPath := keyfile + ".trust"
	networkID, pinned, err := loadPin(pinPath, networkName)
	if err != nil {
		return nil, err
	}
	wallet := &Wallet{
		privateKey:     privateKey,
		publicKey:      base64.StdEncoding.EncodeToString(publicKey),
		networkName:    networkName,
		nodeURL:        nodeURL,
		lookahead:      lookahead,
		client:         node.NewHTTPClient(5 * time.Second), // follows no redirect
		signerSettings: settings,
		signerSecret:   signerSecret,
		statePath:      statePath,
		saved:          saved, // resume the counter, the last name and the newest height
		pinPath:        pinPath,
		networkID:      networkID,
		pinned:         pinned,
	}
	wallet.client.Transport = &tlsPinningTransport{wallet: wallet} // pins a bank's web server by the chain (tlspin.go)
	return wallet, nil
}

// walletState is the small sidecar (<keyfile>.state) that survives a restart. It belongs to one
// network: started on another network name, or on a file of an earlier network, which names none, the
// wallet starts it afresh.
type walletState struct {
	NetworkName string `json:"networkName"`

	// LastPaymentBlockID enforces strictly increasing BlockIDs across this wallet's payments (and its
	// account updates: a block carries one update per account). The ledger freezes a
	// payer whose payments in ONE block together overdraw, so the wallet must never put two signed
	// payments into the world naming the same block: a dishonest intake node could hoard the pair and
	// later propose both. Never signing two same-block payments closes that at the source, whatever any
	// node reports. It is kept here so a restart within the lookahead window cannot reissue a block a
	// still-pending pre-restart payment already named. (The one case local state cannot cover is one key
	// loaded on two machines at once: see ui/USER_MANUAL.md, "One key, one machine".) It only grows, and
	// it never runs more than blockSlack past the verified height in progress + lookahead (see
	// nextPaymentBlockID).
	LastPaymentBlockID int64 `json:"lastPaymentBlockID"`

	// RequestBlockIDs are the blocks of the name requests this wallet signed as their fee payer (spec
	// 7.3). A block prefers a payer's requests, so its payments for that block would lapse: the payment
	// counter skips these blocks.
	RequestBlockIDs []int64 `json:"requestBlockIDs,omitempty"`

	// LastName is the last name a verified state gave this wallet's key, and NewestHeight the height of
	// the newest state the wallet verified (spec 7.2). The wallet refuses an older state, so its node
	// cannot roll it back to before a pending change, and when no state verifies its freeze button
	// still signs a freeze for LastName.
	LastName     string `json:"lastName,omitempty"`
	NewestHeight int64  `json:"newestHeight,omitempty"`

	// FreezeName and FreezeBlockID are the freeze this wallet last sent, until a verified state shows
	// the name frozen (see freezeStatus).
	FreezeName    string `json:"freezeName,omitempty"`
	FreezeBlockID int64  `json:"freezeBlockID,omitempty"`
}

// readWalletState reads <keyfile>.state. Without the file the wallet starts afresh, and so it does on
// a file of another network, or of an earlier network, which names none. A file that is there and
// cannot be read is an error, never a fresh start: it holds the block of the wallet's last payment, and
// a wallet that forgot it could sign a second payment for that block (see nextPaymentBlockID).
func readWalletState(path, networkName string) (walletState, error) {
	fresh := walletState{NetworkName: networkName}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fresh, nil
	}
	var savedState walletState
	if err == nil {
		err = json.Unmarshal(data, &savedState)
	}
	if err != nil {
		return walletState{}, fmt.Errorf("the wallet's state file %s cannot be read (%v): it holds the block of this wallet's last payment, "+
			"so the wallet does not start without it. Restore it, or, once every payment this wallet signed has landed or lapsed, delete it", path, err)
	}
	if savedState.NetworkName != networkName {
		return fresh, nil // another network's, or an earlier network's, which names none
	}
	return savedState, nil
}

// saveState writes saved to <keyfile>.state, whole or not at all: to a temporary file beside it, synced
// and then renamed into place, so a crash or a full disk leaves the last state, never a part of one.
// The caller holds the mutex. Only the payment counter's write must succeed (nextPaymentBlockID); a
// lost write of the rest forgets a height or a name until the next read, and is logged.
func (wallet *Wallet) saveState() error {
	data, err := json.Marshal(wallet.saved)
	if err != nil {
		return err
	}
	temporaryFile, err := os.CreateTemp(filepath.Dir(wallet.statePath), filepath.Base(wallet.statePath)+".tmp*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(temporaryFile.Name()) // nothing left to remove once renamed
	_, err = temporaryFile.Write(data)
	if err == nil {
		err = temporaryFile.Sync()
	}
	if closeErr := temporaryFile.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temporaryFile.Name(), wallet.statePath)
	}
	return err
}

// saveStateOrLog is saveState for what the wallet can afford to forget: it logs a write that failed.
func (wallet *Wallet) saveStateOrLog() {
	if err := wallet.saveState(); err != nil {
		log.Printf("the wallet's state file %s could not be written: %v", wallet.statePath, err)
	}
}

// PublicKey is the wallet's key (base64), the current key of the name it holds, if any.
func (wallet *Wallet) PublicKey() string { return wallet.publicKey }

// pinnedNetworkID is the network id the wallet pinned (trust.go), or "" before its first use.
func (wallet *Wallet) pinnedNetworkID() string {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	return wallet.networkID
}

// signer signs with the wallet's key for the pinned network id (spec 7.2). The wallet signs only after
// it has read a verified state, which pins the id on first use. The signer is built from the private key
// once, since deriving the key can be costly (almost half a signature with ML-DSA-65). In a bank's wallet
// whose key is in the signer program, it is the remote signer (spec §2.7): it asks the signer, which
// refuses a domain not in this client's list with its reason, and checks every answer under the bank's
// key.
func (wallet *Wallet) signer() (signing.Signer, error) {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	if wallet.networkSigner == nil {
		if wallet.networkID == "" {
			return nil, errors.New("no network is pinned yet: the wallet has not read a state its node's validators signed")
		}
		if wallet.signerSettings.url != "" {
			publicKey, _ := base64.StdEncoding.DecodeString(wallet.publicKey)
			wallet.networkSigner = signing.NewRemoteSigner(wallet.signerSettings.url, wallet.signerSettings.client, wallet.signerSecret,
				publicKey, wallet.networkID, signing.NetworkScheme())
		} else {
			signer, err := signing.NewSigner(signing.NetworkScheme(), wallet.networkID, wallet.privateKey)
			if err != nil {
				return nil, err
			}
			wallet.networkSigner = signer
		}
	}
	return wallet.networkSigner, nil
}

// errNotRegistered is why a wallet whose key is no name's current key cannot pay, update or vote: every
// message names its signer, and nodes check it under that name's key.
var errNotRegistered = errors.New("this wallet's key is not the key of any name on the ledger")

// nameOfKey is the name of the account whose current key is publicKey, or "" when there is none.
func nameOfKey(accounts []ledger.Account, publicKey string) string {
	for _, account := range accounts {
		if account.PublicKey == publicKey {
			return account.Name
		}
	}
	return ""
}

// registeredName is the wallet's name in a verified state (spec 7.2): the account whose current key is
// the wallet's key, or errNotRegistered when there is none.
func (wallet *Wallet) registeredName(checkpoint node.Checkpoint) (string, error) {
	if name := nameOfKey(checkpoint.State.Accounts, wallet.PublicKey()); name != "" {
		return name, nil
	}
	return "", errNotRegistered
}

// typedName is a name as a person typed it, lowercased and trimmed (spec 3.2), or an error when that is
// not a name in its one spelling. The pages show the name it returns.
func typedName(typed string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(typed))
	if !ledger.CanonicalName(name) {
		return "", fmt.Errorf("%q is not a name: a name is 1 to 32 lowercase letters, digits and hyphens, starting and ending with a letter or a digit", typed)
	}
	return name, nil
}

// typedKey is a public key as a person pasted it, trimmed, or an error, with the scheme's reason, when
// it is not a key of the network's scheme in its one spelling.
func typedKey(typed string) (string, error) {
	key := strings.TrimSpace(typed)
	if err := signing.ValidatePublicKeyBase64(signing.NetworkScheme(), key); err != nil {
		return "", fmt.Errorf("the new key is not a public key (%v): paste the whole key the other wallet copied", err)
	}
	return key, nil
}

// fingerprint is how the pages show a key (spec 7.2): the first 16 hex digits of the SHA-256 of the raw
// key. A key can be thousands of characters long, so no page prints another name's key in full.
func fingerprint(publicKey string) string {
	raw, _ := base64.StdEncoding.DecodeString(publicKey)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:8])
}

// pendingChange describes an account's pending change, as "key change (to key ab12…)" or "bank change
// (to bank-b)", or is "" when it has none. The change takes effect at the end of block PendingHeight.
func pendingChange(account ledger.Account) string {
	switch {
	case account.PendingKey != "":
		return fmt.Sprintf("key change (to key %s…)", fingerprint(account.PendingKey))
	case account.PendingBank != "":
		return fmt.Sprintf("bank change (to %s)", account.PendingBank)
	}
	return ""
}

// UpdateAccount submits a signed account update for the wallet's name: a description, the name its
// balance backs as stake (a validator's name; its own, for a bank), its public address (a bank's public
// face, or a website), its IP addresses (a validator's are where the others gossip to it) and its TLS
// keys (the hashes of its web server's keys), each list separated by spaces, which replaces the whole
// list. A blank field is left unchanged, and ledger.ClearField ("-") clears it. The update lands when
// the block it names commits. The wallet first checks it against the verified state as a node's intake
// does (ledger.UpdateFitsState, its size measured as signed), so an update that could not apply uses
// up no block; the node refuses, with the reason, one that its own state does not take. Like a
// payment, each update names a block of its own (see nextPaymentBlockID): a block carries one update
// per account, so of two updates naming one block, one would be lost. While a checkpoint from a file
// stands in for the node's (newestVerifiedState), it refuses, as Send does. It returns the update it
// signed, whose delegate the page shows as the wallet read it (spec 3.2).
func (wallet *Wallet) UpdateAccount(description, delegate, publicAddress, ipAddresses, tlsKeys string) (ledger.AccountUpdate, error) {
	delegate, publicAddress = strings.TrimSpace(delegate), strings.TrimSpace(publicAddress)
	ipAddressList, tlsKeyList := strings.Fields(ipAddresses), strings.Fields(tlsKeys) // "-" alone is ledger.ClearField alone, which clears them
	if description == "" && delegate == "" && publicAddress == "" && len(ipAddressList) == 0 && len(tlsKeyList) == 0 {
		return ledger.AccountUpdate{}, errors.New("nothing to update: give a description, a name to delegate to, a public address, IP addresses or TLS keys")
	}
	if delegate != "" && delegate != ledger.ClearField {
		var err error
		if delegate, err = typedName(delegate); err != nil {
			return ledger.AccountUpdate{}, fmt.Errorf("delegate to a validator's name, or %q for none: %w", ledger.ClearField, err)
		}
	}
	checkpoint, keptFrom, err := wallet.newestVerifiedState()
	if err != nil {
		return ledger.AccountUpdate{}, err
	}
	if keptFrom == "file" {
		return ledger.AccountUpdate{}, errors.New("your bank's node can't be read, or its state is older than your file's: try the update again later")
	}
	name, err := wallet.registeredName(checkpoint)
	if err != nil {
		return ledger.AccountUpdate{}, err
	}
	update := ledger.AccountUpdate{Name: name, Delegate: delegate, Description: description, PublicAddress: publicAddress, IPAddresses: ipAddressList,
		TLSKeys: tlsKeyList}
	// The node measures the signed update against the message bound, so check a copy that already has
	// a signature's length and the widest block number (a few bytes more than the real one).
	measured := update
	measured.BlockID, measured.Signature = math.MaxInt64, strings.Repeat("A", signing.SignatureBase64Length(signing.NetworkScheme()))
	if err := ledger.UpdateFitsState(checkpoint.State, measured); err != nil {
		return ledger.AccountUpdate{}, err // the node's intake check, before the update takes a block
	}
	if update.BlockID, err = wallet.nextPaymentBlockID(checkpoint.State.Height + 1); err != nil {
		return ledger.AccountUpdate{}, err
	}
	signer, err := wallet.signer()
	if err != nil {
		return ledger.AccountUpdate{}, err
	}
	signedUpdate, err := ledger.SignAccountUpdate(signer, update)
	if err != nil {
		return ledger.AccountUpdate{}, err
	}
	return signedUpdate, wallet.postJSON("/hdls/update", signedUpdate)
}

// nextPaymentBlockID names the block a new payment, or account update, clears in: near-future
// (heightInProgress + lookahead), and always past the last block this wallet named, so the counter
// never goes back. Two payments in quick succession therefore land in consecutive blocks instead of
// sharing one — see LastPaymentBlockID for why sharing a block must never happen. heightInProgress is
// the height in progress of the verified state the caller acts on (Send, UpdateAccount), never a height
// a node merely reports: its validators signed it, so no node can push the counter far ahead, and the
// wallet refuses a state older than the newest it verified, so a node that lies can only make a payment
// miss its block. It skips the blocks of the requests this wallet pays for (RequestBlockIDs). The
// block, skips included, is never more than blockSlack past heightInProgress + lookahead. Past that the
// wallet refuses to sign until the chain advances: payments that name the blocks before it may still
// be pending, as after a burst.
func (wallet *Wallet) nextPaymentBlockID(heightInProgress int64) (int64, error) {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	window := heightInProgress + wallet.lookahead
	blockID := max(window, wallet.saved.LastPaymentBlockID+1)
	wallet.saved.RequestBlockIDs = slices.DeleteFunc(wallet.saved.RequestBlockIDs, func(requestBlockID int64) bool { return requestBlockID < heightInProgress })
	for slices.Contains(wallet.saved.RequestBlockIDs, blockID) {
		blockID++ // a request this wallet pays for names that block, and the payment would lapse there
	}
	if blockID > window+blockSlack {
		return 0, fmt.Errorf("this wallet's payments, updates and requests already name the blocks up to %d, as far past the height in progress %d as a payment may go: wait for the chain to advance", blockID-1, heightInProgress)
	}
	wallet.saved.LastPaymentBlockID = blockID
	// On disk before the payment is signed, so a restart resumes here. A payment whose block is not on
	// disk is not signed: after a restart the wallet would name that block again, and two payments for
	// one block can together overdraw the name, which freezes it (ledger.OverdrawingPayers).
	if err := wallet.saveState(); err != nil {
		return 0, fmt.Errorf("the wallet's state file %s could not be written (%v), so nothing was signed: the wallet must record a payment's block before it signs it", wallet.statePath, err)
	}
	return blockID, nil
}

// keepRequestBlock records the block of a request this wallet signed as its fee payer, so the payment
// counter skips it (spec 7.3).
func (wallet *Wallet) keepRequestBlock(blockID int64) {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	if !slices.Contains(wallet.saved.RequestBlockIDs, blockID) {
		wallet.saved.RequestBlockIDs = append(wallet.saved.RequestBlockIDs, blockID)
		wallet.saveStateOrLog()
	}
}

// maxStatusBytes bounds a read of the node's /hdls/status, whose honest answer is under 200 bytes.
const maxStatusBytes = 4 << 10

// maxReceiptBytes bounds a read of the node's receipt for a payment, whose honest answer is one
// signature and a few hundred bytes (about 4.6 KB with ML-DSA-65): 16 KiB, or three signatures' length
// for a scheme whose signatures are larger.
var maxReceiptBytes = max(16<<10, 3*int64(signing.SignatureBase64Length(signing.NetworkScheme())))

// status is what the node's /hdls/status answers: the height in progress, one above its committed
// height, and the network id it serves (readStatus).
func (wallet *Wallet) status() (heightInProgress int64, networkID string, err error) {
	return readStatus(context.Background(), wallet.client, wallet.nodeURL+"/hdls/status")
}

// readStatus is what a node answers at statusURL, its /hdls/status. Like every answer the wallet reads
// from a node, which it does not trust, it is refused with a status of 300 or more, a redirect
// included, and read only up to a bound: here maxStatusBytes. The wallet reads its own node's status,
// and the other banks' nodes' (checkOtherBanks), until requestContext ends.
func readStatus(requestContext context.Context, client *http.Client, statusURL string) (heightInProgress int64, networkID string, err error) {
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, statusURL, nil)
	if err != nil {
		return 0, "", err
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return 0, "", fmt.Errorf("the node answered its status with %s", response.Status)
	}
	var status struct {
		HeightInProgress int64  `json:"heightInProgress"`
		NetworkID        string `json:"networkId"`
	}
	err = json.NewDecoder(io.LimitReader(response.Body, maxStatusBytes)).Decode(&status)
	return status.HeightInProgress, status.NetworkID, err
}

// height is the node's height in progress as its /hdls/status reports it, unverified. A freeze and a
// drafted request name their block from it (a freeze must work when no state verifies); payments and
// updates take theirs from the verified state (nextPaymentBlockID). A report that outruns the last
// accepted one by more than blockSlack plus one block per millisecond since then (faster than any node
// commits) is ignored in favour of that last one, so a single wild answer cannot send a freeze or a
// draft to a block far ahead.
func (wallet *Wallet) height() (int64, error) {
	heightInProgress, _, err := wallet.status()
	if err != nil {
		return 0, err
	}
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	if !wallet.heightSeenAt.IsZero() && heightInProgress > wallet.heightSeen+blockSlack+time.Since(wallet.heightSeenAt).Milliseconds() {
		return wallet.heightSeen, nil
	}
	wallet.heightSeen, wallet.heightSeenAt = heightInProgress, time.Now()
	return heightInProgress, nil
}

// paymentReview is what the wallet shows before it signs a payment (spec 7.3): the payee's name, as the
// wallet read what was typed, and its bank of record in the verified state, so a lookalike name shows
// a bank the payer does not expect.
type paymentReview struct {
	To, Amount, Bank string
}

// ReviewPayment checks a payment against a verified state, and signs and sends nothing: the amount is
// positive, the wallet holds a name, and the payment passes the checks a node's intake makes against
// that state (ledger.PaymentFitsState and ledger.CreditFitsBalanceCap). So a payment the ledger's rules
// refuse uses up no block of the payment counter (Send takes one only after this).
func (wallet *Wallet) ReviewPayment(checkpoint node.Checkpoint, recipient, amount string) (paymentReview, error) {
	parsedAmount, err := parseAmount(amount)
	if err != nil {
		return paymentReview{}, fmt.Errorf("invalid amount %q: %w", amount, err)
	}
	if parsedAmount.Sign() <= 0 {
		return paymentReview{}, errors.New("amount must be positive")
	}
	// A payment is to a name, which every node looks up in its own state: the wallet's node never
	// translates it, so a dishonest node cannot remap it to its own key.
	to, err := typedName(recipient)
	if err != nil {
		return paymentReview{}, fmt.Errorf("pay a name: %w", err)
	}
	name, err := wallet.registeredName(checkpoint)
	if err != nil {
		return paymentReview{}, err
	}
	payment := ledger.Payment{From: name, To: to, Amount: parsedAmount}
	if err := ledger.PaymentFitsState(checkpoint.State, payment); err != nil {
		return paymentReview{}, err
	}
	if !ledger.CreditFitsBalanceCap(checkpoint.State, payment) {
		return paymentReview{}, fmt.Errorf("it would lift %s above the largest balance the network allows (MaxAccountBalance)", to)
	}
	payee, _ := ledger.FindAccount(checkpoint.State.Accounts, to)
	return paymentReview{To: to, Amount: ledger.FormatAmount(parsedAmount), Bank: payee.Bank}, nil
}

// Send builds, signs and submits a payment from the wallet's name to the name `recipient`, after the
// checks of ReviewPayment, and returns the node's signed receipt plus whether that receipt is genuinely
// trustworthy: it must name a validator this wallet pinned (trust.go), verify under the key pinned for
// that name, and acknowledge THIS payment (its PaymentID matches) — a dishonest non-validator can
// otherwise self-sign a receipt over an unrelated payment. The receipt is still only a provisional
// acceptance; final assurance is the block's commit.
//
// While a checkpoint from a file stands in for the node's (newestVerifiedState), because the node's
// checkpoint can't be read or its state is older than the file's, Send refuses before it signs or takes
// a block of the counter: a payment posted to that node may never reach a bank, yet it would use up a
// block named from the file's height. The page says to save the payment as text (SavePayment) instead.
func (wallet *Wallet) Send(recipient, amount string) (ledger.Receipt, bool, error) {
	checkpoint, keptFrom, err := wallet.newestVerifiedState()
	if err != nil {
		return ledger.Receipt{}, false, err
	}
	if keptFrom == "file" {
		return ledger.Receipt{}, false, errors.New("your bank's node can't be read, or its state is older than your file's: save the payment as text, and hand it to whoever can reach a bank")
	}
	payment, err := wallet.signPayment(checkpoint, recipient, amount)
	if err != nil {
		return ledger.Receipt{}, false, err
	}
	body, _ := json.Marshal(payment)
	response, err := wallet.client.Post(wallet.nodeURL+"/hdls/pay", "application/json", bytes.NewReader(body))
	if err != nil {
		// The node may hold the payment though its answer was lost: a second one now could pay twice.
		return ledger.Receipt{}, false, fmt.Errorf("the payment was signed for block %d, but sending it to the node failed (%v): it may have arrived, and then it clears in that block. "+
			"Check your balance once block %d has passed before you pay again", payment.BlockID, err, payment.BlockID)
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		responseBody, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return ledger.Receipt{}, false, fmt.Errorf("node rejected payment: %s", string(responseBody))
	}
	var receipt ledger.Receipt
	// Best-effort: a node may accept without a receipt, and one past maxReceiptBytes is not read.
	_ = json.NewDecoder(io.LimitReader(response.Body, maxReceiptBytes)).Decode(&receipt)
	pinnedKey := wallet.pinnedKey(receipt.Node)
	verified := receipt.Node != "" && receipt.Signature != "" && pinnedKey != "" &&
		receipt.PaymentID == ledger.PaymentID(payment) &&
		receipt.Verify(signing.NetworkScheme(), wallet.pinnedNetworkID(), pinnedKey)
	return receipt, verified, nil
}

// signPayment checks a payment against checkpoint, a verified state, as ReviewPayment does, and signs it
// from the wallet's name, for a near-future block unique among this wallet's payments, counted from that
// state's height in progress (nextPaymentBlockID). Send posts what it signs, and SavePayment saves it as
// text: both take a block of the one counter.
func (wallet *Wallet) signPayment(checkpoint node.Checkpoint, recipient, amount string) (ledger.Payment, error) {
	review, err := wallet.ReviewPayment(checkpoint, recipient, amount)
	if err != nil {
		return ledger.Payment{}, err
	}
	name, _ := wallet.registeredName(checkpoint) // ReviewPayment found it
	blockID, err := wallet.nextPaymentBlockID(checkpoint.State.Height + 1)
	if err != nil {
		return ledger.Payment{}, err
	}
	signer, err := wallet.signer()
	if err != nil {
		return ledger.Payment{}, err
	}
	parsedAmount, _ := ledger.ParseAmount(review.Amount)
	return ledger.SignPayment(signer, ledger.Payment{From: name, To: review.To, Amount: parsedAmount, BlockID: blockID})
}

// savedPayment is a payment the wallet signed and saved as text (SavePayment): to whom, how much, the
// block it names, and the text to carry.
type savedPayment struct {
	To, Amount, Text string
	BlockID          int64
}

// SavePayment signs a payment as Send does, after the same checks and from the same counter, and
// returns it as text instead of sending it (spec §7.8): a bundle of this one payment, which anyone can
// carry to any bank, and which that bank imports (POST /hdls/bundle on its operator node). Its block
// counts from checkpoint, the page's verified state: a checkpoint from a file when the node can't be
// reached (LoadCarriedCheckpoint). A bank must import it before that block passes, or it lapses and
// takes nothing. The wallet keeps it as the payment saved last (lastSavedPayment).
func (wallet *Wallet) SavePayment(checkpoint node.Checkpoint, recipient, amount string) (savedPayment, error) {
	payment, err := wallet.signPayment(checkpoint, recipient, amount)
	if err != nil {
		return savedPayment{}, err
	}
	header := node.BundleHeader{Bundle: node.BundleVersion, NetworkID: wallet.pinnedNetworkID(), From: payment.From, HeightInProgress: checkpoint.State.Height + 1}
	bundle := node.EncodeBundle(header, []node.Message{{Type: node.MessagePayment, Payment: &payment}}, node.MaxBundleBytes)
	saved := savedPayment{To: payment.To, Amount: ledger.FormatAmount(payment.Amount), Text: string(bundle), BlockID: payment.BlockID}
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	wallet.lastSaved = &saved
	return saved, nil
}

// lastSavedPayment is the payment SavePayment saved last, or nil when it saved none since the start.
func (wallet *Wallet) lastSavedPayment() *savedPayment {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	return wallet.lastSaved
}

// parseAmount reads an amount a person typed with the network's own parser, so whatever it accepts
// every node accepts, and also takes a leading decimal point: ".5" is 0.5.
func parseAmount(typed string) (*big.Rat, error) {
	typed = strings.TrimSpace(typed)
	if strings.HasPrefix(typed, ".") {
		typed = "0" + typed
	}
	return ledger.ParseAmount(typed)
}

// pinnedKey returns the key this wallet pinned (trust.go) for the validator named `validatorName`,
// never one the node merely lists, or "" if that name is not pinned or nothing is pinned yet.
func (wallet *Wallet) pinnedKey(validatorName string) string {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	if wallet.pinned == nil {
		return ""
	}
	return wallet.pinned.PublicKey(validatorName)
}

// Freeze signs a freeze of the wallet's own name and submits it (spec 7.3). A freeze takes no value of
// the payment counter: it names the block height + lookahead, or the name's pending change's block if
// that is sooner, since freezes apply before due changes and so the freeze still cancels it. The height
// is the verified state's height in progress, as for a payment, so a node cannot make the freeze name a
// block no verified state will reach, which would hide that it did not land. When a state the wallet
// verified before stands in for the node's (newestVerifiedState), the chain may have gone past it: the
// height is then the one the node reports, if that is later. When no state verifies (its banks
// re-keyed, or its node misbehaves), it freezes the last name a verified state gave this wallet's key,
// at the height the node reports, the only one left. The wallet keeps the freeze it sent until a
// verified state shows the name frozen (freezeStatus).
func (wallet *Wallet) Freeze() (ledger.NameRequest, error) {
	var name string
	var blockID int64
	if checkpoint, keptFrom, err := wallet.newestVerifiedState(); err == nil {
		if name, err = wallet.registeredName(checkpoint); err != nil {
			return ledger.NameRequest{}, err
		}
		heightInProgress := checkpoint.State.Height + 1
		if keptFrom != "" {
			if reported, err := wallet.height(); err == nil {
				heightInProgress = max(heightInProgress, reported)
			}
		}
		blockID = heightInProgress + wallet.lookahead
		account, _ := ledger.FindAccount(checkpoint.State.Accounts, name)
		if account.PendingHeight >= heightInProgress && account.PendingHeight < blockID {
			blockID = account.PendingHeight
		}
	} else if name = wallet.lastName(); name == "" {
		return ledger.NameRequest{}, fmt.Errorf("no state verifies (%v), and this wallet has never held a name to freeze", err)
	} else {
		height, err := wallet.height()
		if err != nil {
			return ledger.NameRequest{}, err
		}
		blockID = height + wallet.lookahead
	}
	signer, err := wallet.signer()
	if err != nil {
		return ledger.NameRequest{}, err
	}
	freeze, err := ledger.SignAsRequestor(signer, ledger.NameRequest{Kind: ledger.FreezeKind, Name: name, Requestor: name, BlockID: blockID})
	if err != nil {
		return ledger.NameRequest{}, err
	}
	if err := wallet.postJSON("/hdls/name-request", freeze); err != nil {
		return ledger.NameRequest{}, err
	}
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	wallet.saved.FreezeName, wallet.saved.FreezeBlockID = name, blockID
	wallet.saveStateOrLog()
	return freeze, nil
}

// lastName is the last name a verified state gave this wallet's key, or "" when none ever did.
func (wallet *Wallet) lastName() string {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	return wallet.saved.LastName
}

// freezeStatus says what became of the freeze this wallet last sent (spec 7.3), given the verified
// state, or nil when none verifies: "" once a verified state shows its name frozen, when the wallet
// forgets it (the page then says the name is frozen); a warning that it did not land once its block
// has committed without that; and otherwise that it was sent.
func (wallet *Wallet) freezeStatus(state *ledger.LedgerState) string {
	wallet.mutex.Lock()
	defer wallet.mutex.Unlock()
	name, blockID := wallet.saved.FreezeName, wallet.saved.FreezeBlockID
	if name == "" {
		return ""
	}
	if state != nil {
		if account, _ := ledger.FindAccount(state.Accounts, name); account.Frozen {
			wallet.saved.FreezeName, wallet.saved.FreezeBlockID = "", 0
			wallet.saveStateOrLog()
			return ""
		}
		if state.Height >= blockID {
			return fmt.Sprintf("Your freeze of %s for block %d did not land: block %d has passed and %s is not frozen. Contact your bank, or another bank.", name, blockID, blockID, name)
		}
	}
	return fmt.Sprintf("Your freeze of %s was sent for block %d. It is not confirmed until a verified state shows %s frozen.", name, blockID, name)
}

// postJSON posts body to the node, and returns the node's reason when it refuses it, or says that the
// node does not serve path at all, and for a certificate where to submit it.
func (wallet *Wallet) postJSON(path string, body any) error {
	data, _ := json.Marshal(body)
	response, err := wallet.client.Post(wallet.nodeURL+path, "application/json", bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusNotFound && (path == "/hdls/parameter-vote" || path == "/hdls/reassignment-vote"):
		// A bank's public face (cmd/fetcher) passes on a customer's payment, account update and name
		// request, and answers 404 to any other submission: the two certificates are submitted on the
		// bank's operator node (spec §8). Its answer tells the two kinds of node apart: the wallet
		// probes no route.
		return fmt.Errorf("this node does not take %s: votes are submitted on the bank's operator node, not at its public address, which passes on only payments, account updates and name requests", path)
	case response.StatusCode == http.StatusNotFound:
		return fmt.Errorf("this node does not take %s: it answered %s", path, response.Status)
	}
	if response.StatusCode >= 300 {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("node rejected the submission: %s", string(message))
	}
	return nil
}
