package ledger

import "testing"

// The roots of the topology are exact: for a count of participants that is a whole power, the group
// size is its root, never the next whole number, which a floating-point root gave for some (125 gave a
// group of 6 in three dimensions).
func TestCeilingRootIsExact(t *testing.T) {
	for root := 1; root <= 40; root++ {
		power := 1
		for exponent := 1; exponent <= 5; exponent++ {
			power *= root
			if got := ceilingRoot(power, exponent); got != root {
				t.Errorf("the %d-th root of %d is %d, want %d", exponent, power, got, root)
			}
			if got := ceilingRoot(power+1, exponent); exponent > 1 && got != root+1 {
				t.Errorf("the %d-th root of %d, rounded up, is %d, want %d", exponent, power+1, got, root+1)
			}
		}
	}
	if got := ceilingRoot(1_000_000_000, 2); got != 31623 {
		t.Errorf("the square root of 10^9, rounded up, is %d, want 31623", got)
	}
	if groupSize, dimension := GroupParameters(125, 12); groupSize != 5 || dimension != 3 {
		t.Errorf("125 participants at 12 peers: group %d in %d dimensions, want 5 in 3", groupSize, dimension)
	}
}
