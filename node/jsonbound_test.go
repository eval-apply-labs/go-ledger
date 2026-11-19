package node

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eval-apply-labs/go-ledger/consensus"
	"github.com/eval-apply-labs/go-ledger/ledger"
)

// TestBoundedJSONRefusesADenseBody: a body of empty elements, which would decode to a hundred bytes of
// memory for each three of JSON, fails before it is decoded whole, in every form an element can take.
func TestBoundedJSONRefusesADenseBody(t *testing.T) {
	for _, element := range []string{"{}", "null", "0", "[]", `""`, "[0]"} {
		body := `{"Commit":{"Votes":[` + strings.Repeat(element+",", 1<<20) + element + `]}}`
		var checkpoint Checkpoint
		err := json.NewDecoder(BoundedJSON(strings.NewReader(body), MaxCheckpointBytes)).Decode(&checkpoint)
		if err == nil {
			t.Errorf("a checkpoint of a million votes written %s decoded", element)
		}
		if votes := len(checkpoint.Commit.Votes); votes > 2*freeJSONValues {
			t.Errorf("a checkpoint of votes written %s: %d were decoded before the bound stopped it", element, votes)
		}
		if jsonWithinValueBound([]byte(body)) {
			t.Errorf("a line of a million votes written %s is within the bound", element)
		}
	}
}

// TestBoundedJSONCountsAHashAsOneValue: 32 bare numbers are one value, 33 are 33, and numbers inside a
// string count for nothing.
func TestBoundedJSONCountsAHashAsOneValue(t *testing.T) {
	hash := "[" + strings.Repeat("0,", 31) + "0]"
	values := func(text string) int64 {
		count := jsonValueCount{numbers: -1}
		count.add([]byte(text))
		return count.values
	}
	for text, want := range map[string]int64{
		hash:                                  1,
		"[" + strings.Repeat("0,", 32) + "0]": 33,
		`{"a":` + hash + `,"b":` + hash + `}`: 4,
		`["0,0,0,{[\"{,"]`:                    1,
		`[1,2,"x"]`:                           3,
		`[[1,2],[3,4]]`:                       4,
	} {
		if got := values(text); got != want {
			t.Errorf("%s holds %d values, want %d", text, got, want)
		}
	}
}

// TestHonestMessagesAreWithinTheValueBound: what a proposer holds at its first height, its proposal with
// its block and its vote, and its checkpoint, pass the bound with room to spare.
func TestHonestMessagesAreWithinTheValueBound(t *testing.T) {
	names := validatorNames(4)
	var accounts []ledger.Account
	for _, name := range names {
		accounts = append(accounts, testAccount(name, "1"))
	}
	genesis := testGenesis(accounts, time.Hour, 0) // no timer fires during the test
	proposer := New(testConfig(staticChain(names...), consensus.NewValidatorSet(validatorsOf(names)).ProposerAt(1, 0), genesis), &recordingTransport{})
	proposer.Start()
	defer proposer.Stop()
	checkpoint, _ := json.Marshal(proposer.Snapshot().checkpoint())
	texts := append(bytes.Split(proposer.ExportBundle(), []byte("\n")), checkpoint)
	if len(texts) < 4 {
		t.Fatalf("premise: the bundle holds a header, a proposal and a vote, not %d lines", len(texts)-1)
	}
	// The densest honest element, whatever the scheme: an account of a one-letter name that sets nothing,
	// under a 32-byte key.
	smallestAccount, _ := json.Marshal(ledger.Account{Name: "a", PublicKey: base64.StdEncoding.EncodeToString(make([]byte, 32)), Amount: new(big.Rat)})
	texts = append(texts, smallestAccount)
	for _, text := range texts {
		count := jsonValueCount{numbers: -1}
		count.add(text)
		if count.values > count.bytes/bytesPerJSONValue {
			t.Errorf("%d values in %d bytes, over the bound even without its free values: %.80s", count.values, count.bytes, text)
		}
	}
}

// TestFetchesAskForNoCompression: a peer that answers gzip to a client that did not ask for it is not
// decompressed, so the bytes read are the bytes sent.
func TestFetchesAskForNoCompression(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Accept-Encoding") != "" {
			t.Errorf("the fetch asked for %q", request.Header.Get("Accept-Encoding"))
		}
		responseWriter.Header().Set("Content-Encoding", "gzip")
		compressed := gzip.NewWriter(responseWriter)
		compressed.Write([]byte(`{"Commit":{"Votes":[` + strings.Repeat("{},", 1<<20) + `{}]}}`))
		compressed.Close()
	}))
	defer server.Close()
	for name, client := range map[string]*http.Client{"NewHTTPClient": NewHTTPClient(5 * time.Second), "catchUpClient": catchUpClient()} {
		if checkpoint, err := fetchCheckpoint(client, server.URL, MaxCheckpointBytes); err == nil || len(checkpoint.Commit.Votes) > 0 {
			t.Errorf("%s: a gzip answer of a million empty votes was read: %d votes, err %v", name, len(checkpoint.Commit.Votes), err)
		}
	}
}
