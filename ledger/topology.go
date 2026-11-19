package ledger

// GroupParameters derives (groupSize k, dimension d) for the Hypernode gossip topology from the
// participant count and the agreed max-peers-per-node, choosing the smallest dimension whose fan-out
// fits maxPeers. The dimension d is how many relay hops a message takes to reach every node — the
// load-bearing link between the exchange window and the number of nodes reachable within it, so it
// lives here (in the committed-state layer) where governance can check a timing profile against it.
// Faithful to the original Hypernode setGroupParameters (throws replaced by clamps); maxPeers <= 0
// (or a tiny network) degenerates to one dimension = all-to-all. The roots are whole-number arithmetic
// (ceilingRoot): a parameter change is valid only if its step timeout covers the dimension, so every
// node must compute the same one, and a floating-point root lands a rounding step beside a whole
// number (the cube root of 125 above 5), where the next whole number up depends on the machine.
func GroupParameters(participants, maxPeers int) (groupSize, dimension int) {
	if participants <= 0 {
		return 0, 0
	}
	if maxPeers <= 0 || participants < maxPeers {
		return participants, 1 // no cap / tiny network → one dimension = all-to-all
	}
	if participants > 1_000_000_000 {
		participants = 1_000_000_000
	}
	exponent := 1
	connections := (participants - 1) * 3
	for maxPeers < connections {
		exponent++
		newConnections := exponent * (ceilingRoot(participants, exponent) - 1)
		if newConnections >= connections { // past the asymptote — more dimensions stop helping
			exponent--
			break
		}
		connections = newConnections
		if exponent > 60 {
			break
		}
	}
	groupSize = ceilingRoot(participants, exponent)
	if groupSize < 2 {
		groupSize = 2
	}
	return groupSize, exponent
}

// ceilingRoot is the least whole number whose exponent-th power is at least value: the exponent-th root
// of value, rounded up, in whole-number arithmetic. value is at least 1 and exponent at least 1.
func ceilingRoot(value, exponent int) int {
	if exponent == 1 {
		return value
	}
	for root := 1; ; root++ {
		power := 1
		for i := 0; i < exponent && power < value; i++ {
			power *= root // at most value-1 times root, which is at most value: no overflow
		}
		if power >= value {
			return root
		}
	}
}
