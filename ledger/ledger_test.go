package ledger

import (
	"math/big"
	"slices"
	"testing"
)

func rational(literal string) *big.Rat {
	value, valid := new(big.Rat).SetString(literal)
	if !valid {
		panic("bad rational literal: " + literal)
	}
	return value
}

func total(accounts []Account) *big.Rat {
	sum := new(big.Rat)
	for _, account := range accounts {
		sum.Add(sum, account.Amount)
	}
	return sum
}

// balance is the balance of the account named `name`, or zero when there is none.
func balance(accounts []Account, name string) *big.Rat {
	for _, account := range accounts {
		if account.Name == name {
			return account.Amount
		}
	}
	return new(big.Rat)
}

// B1: a negative-amount payment must not mint money to the payer.
func TestNegativeAmountPaymentDoesNotMint(t *testing.T) {
	accounts := []Account{{Name: "a", Amount: rational("10")}, {Name: "b", Amount: rational("5")}}
	before := total(accounts)
	after := ProcessPayments(accounts, []Payment{{From: "a", To: "a", Amount: rational("-1000000")}}, rational("0.1"))
	if total(after).Cmp(before) > 0 {
		t.Fatalf("supply was minted: before=%s after=%s", before.FloatString(2), total(after).FloatString(2))
	}
}

// B2: a payment from a non-existent account must not mint money to the payee.
func TestPhantomPayerPaymentDoesNotMint(t *testing.T) {
	accounts := []Account{{Name: "b", Amount: rational("5")}}
	before := total(accounts)
	after := ProcessPayments(accounts, []Payment{{From: "ghost", To: "b", Amount: rational("1000000")}}, rational("0.1"))
	if total(after).Cmp(before) > 0 {
		t.Fatalf("supply was minted: before=%s after=%s", before.FloatString(2), total(after).FloatString(2))
	}
}

// A payment to a name with no account moves nothing and creates no account: names come into being
// only through the genesis (and, later, registration), never by being paid.
func TestPaymentToANameWithNoAccountMovesNothing(t *testing.T) {
	accounts := []Account{{Name: "a", Amount: rational("10")}}
	after := ProcessPayments(accounts, []Payment{{From: "a", To: "nobody", Amount: rational("3")}}, rational("0.1"))
	if len(after) != 1 || balance(after, "a").Cmp(rational("10")) != 0 {
		t.Fatalf("a payment to a name with no account changed the accounts: %v", after)
	}
}

// C3 regression (external review): a NEGATIVE transaction cost must not mint. Unclamped, a negative
// cost credits each payee Amount-cost > Amount (minting |cost| per payment) and lets negative
// amounts past the below-cost filter, re-opening the B1 mint. ProcessPayments clamps it to zero, so
// the behaviour matches the nil-cost case exactly.
func TestNegativeTransactionCostDoesNotMint(t *testing.T) {
	accounts := []Account{{Name: "a", Amount: rational("10")}, {Name: "b", Amount: rational("5")}}
	before := total(accounts)
	after := ProcessPayments(accounts, []Payment{
		{From: "a", To: "b", Amount: rational("3")},
		{From: "b", To: "a", Amount: rational("-1")}, // must stay excluded
	}, rational("-1"))
	if total(after).Cmp(before) > 0 {
		t.Fatalf("a negative cost minted supply: before=%s after=%s", before.FloatString(2), total(after).FloatString(2))
	}
	if balance(after, "b").Cmp(rational("8")) != 0 {
		t.Errorf("b = %s, want 8 (the full amount, no negative-fee bonus)", balance(after, "b").FloatString(2))
	}
	if balance(after, "a").Cmp(rational("7")) != 0 {
		t.Errorf("a = %s, want 7 (the negative-amount payment must not credit the payer)", balance(after, "a").FloatString(2))
	}
	if total(after).Cmp(before) != 0 {
		t.Errorf("supply changed under a negative cost: %s -> %s", before.FloatString(2), total(after).FloatString(2))
	}
}

// A payer whose payments in one block together overdraw pays nothing in it and keeps its balance: the
// payee receives nothing, and the supply is unchanged. OverdrawingPayers names it, for the block to
// freeze. (The two payments differ in Comment: identical content would collapse to one and not overdraw.)
func TestOverdrawCancelsThePayersPayments(t *testing.T) {
	accounts := []Account{{Name: "a", Amount: rational("10")}, {Name: "b", Amount: rational("5")}}
	before := total(accounts)
	overdraw := []Payment{
		{From: "a", To: "b", Amount: rational("6")},
		{From: "a", To: "b", Amount: rational("6"), Comment: "second"},
	}
	after := ProcessPayments(accounts, overdraw, rational("0.1"))
	if len(after) != 2 || after[0].Name != "a" || after[0].Amount.Cmp(rational("10")) != 0 {
		t.Fatalf("the overdrawing payer must keep its 10: %v", after)
	}
	if balance(after, "b").Cmp(rational("5")) != 0 {
		t.Errorf("b = %s, want 5 (an overdrawing payer's payments must not pay out)", balance(after, "b").FloatString(2))
	}
	if total(after).Cmp(before) != 0 {
		t.Errorf("the supply moved from %s to %s", before.FloatString(2), total(after).FloatString(2))
	}
	if payers := OverdrawingPayers(accounts, overdraw, rational("0.1")); len(payers) != 1 || !payers["a"] {
		t.Errorf("the overdrawing payers are %v, want a alone", payers)
	}
	if payers := OverdrawingPayers(accounts, overdraw[:1], rational("0.1")); len(payers) != 0 {
		t.Errorf("one payment within the balance overdraws: %v", payers)
	}
}

// A nil TransactionCost (an unset parameter) must not panic — it is treated as a zero cost, so a
// payment transfers its full amount and negatives are still excluded.
func TestNilTransactionCostTreatedAsZero(t *testing.T) {
	accounts := []Account{{Name: "a", Amount: rational("10")}, {Name: "b", Amount: rational("5")}}
	before := total(accounts)
	after := ProcessPayments(accounts, []Payment{
		{From: "a", To: "b", Amount: rational("3")},
		{From: "b", To: "a", Amount: rational("-1")}, // still excluded under a zero cost
	}, nil)
	if balance(after, "a").Cmp(rational("7")) != 0 {
		t.Errorf("a = %s, want 7 (no fee burned)", balance(after, "a").FloatString(2))
	}
	if balance(after, "b").Cmp(rational("8")) != 0 {
		t.Errorf("b = %s, want 8 (full amount received)", balance(after, "b").FloatString(2))
	}
	if total(after).Cmp(before) != 0 {
		t.Errorf("supply changed under a nil cost: %s -> %s", before.FloatString(2), total(after).FloatString(2))
	}
}

// A legitimate payment still transfers value (minus the burned transaction cost).
func TestNormalPaymentStillWorks(t *testing.T) {
	accounts := []Account{{Name: "a", Amount: rational("10")}, {Name: "b", Amount: rational("5")}}
	after := ProcessPayments(accounts, []Payment{{From: "a", To: "b", Amount: rational("3")}}, rational("0.1"))
	if balance(after, "a").Cmp(rational("7")) != 0 {
		t.Errorf("a = %s, want 7", balance(after, "a").FloatString(2))
	}
	if balance(after, "b").Cmp(rational("7.9")) != 0 {
		t.Errorf("b = %s, want 7.9", balance(after, "b").FloatString(2))
	}
}

// An overdraw cancels the payer's payments and nothing else. Credits the payer receives in the same
// block land as usual, on the balance it had, and the payer keeps its account: name, key, delegation,
// address. A credit from another overdrawing payer does not land.
func TestOverdrawSemantics(t *testing.T) {
	overdraw := []Payment{
		{From: "a", To: "b", Amount: rational("6")},
		{From: "a", To: "b", Amount: rational("6"), Comment: "second"},
	}
	for _, testCase := range []struct {
		name    string
		credits []Payment
		want    string // a's balance afterwards
	}{
		{"no credit", nil, "10"},
		{"credited", []Payment{{From: "c", To: "a", Amount: rational("0.3")}}, "10.2"},
		{"credit of exactly the cost", []Payment{{From: "c", To: "a", Amount: rational("0.1")}}, "10"},
		{"credit from another overdrawing payer", []Payment{
			{From: "d", To: "a", Amount: rational("0.9")},
			{From: "d", To: "a", Amount: rational("0.9"), Comment: "second"},
		}, "10"},
	} {
		payer := Account{Name: "a", PublicKey: "key-a", Amount: rational("10"), Delegate: "v1", PublicAddress: "http://a", IPAddresses: []string{"10.0.0.1"}}
		accounts := []Account{payer, {Name: "b", Amount: rational("5")}, {Name: "c", Amount: rational("5")}, {Name: "d", Amount: rational("1")}}
		after := ProcessPayments(accounts, append(append([]Payment(nil), overdraw...), testCase.credits...), rational("0.1"))
		if balance(after, "b").Cmp(rational("5")) != 0 {
			t.Errorf("%s: b = %s, want 5 (an overdrawing payer's payments must not pay out)", testCase.name, balance(after, "b").FloatString(2))
		}
		payerAfter := after[0]
		switch {
		case payerAfter.Amount.Cmp(rational(testCase.want)) != 0:
			t.Errorf("%s: a = %s, want %s", testCase.name, payerAfter.Amount.FloatString(2), testCase.want)
		case payerAfter.Name != "a" || payerAfter.PublicKey != "key-a" || payerAfter.Delegate != "v1" || payerAfter.PublicAddress != "http://a" ||
			!slices.Equal(payerAfter.IPAddresses, []string{"10.0.0.1"}):
			t.Errorf("%s: a lost its attributes: %+v", testCase.name, payerAfter)
		}
	}
}
