package node

import (
	"net"
	"slices"
	"strconv"
)

// resolvePeersFromState makes the network SELF-DESCRIBING — the on-chain peer DNS. It sets the
// transport's gossip peers from the committed IP addresses of the CURRENT validators (each validator
// publishes them in the genesis or by an account update), so the committed state IS the address book.
//
// Once EVERY current validator has an IP address, the peers are this node's Hypernode neighbours among
// them, and the configured peers are no longer used. Until then, or when a validator's addresses go
// again (it cleared them by an update, or a name without any was seated), the peers are the configured
// ones and, with them, every other validator that has published: a validator without an address is
// then reached only where a config lists it, and takes away no other peer. So one validator cannot, by
// clearing its own addresses, leave the others with no peers at all, as it could when the configured
// peers alone stood in, which a bank's config need not list. The topology is not applied to an
// incomplete list: among only the validators that have published it would have them gossip to each
// other alone, and the network could lose its quorum; every one of them is a peer instead, which
// costs sends and never a link. The configured peers are saved when a resolution is first applied.
// Only HTTPTransport has both SetPeers and Peers. For any other transport (the in-memory test networks)
// it is a no-op, so tests are unaffected.
func (node *Node) resolvePeersFromState() {
	transport, transportSupportsResolution := node.transport.(interface {
		SetPeers([][]string)
		Peers() [][]string
	})
	if !transportSupportsResolution {
		return
	}
	resolvedAddresses, complete := node.resolvedPeerAddresses()
	if len(resolvedAddresses) == 0 && !node.peersResolved {
		return // nothing published, and the configured peers are in use
	}
	if !node.peersResolved {
		node.configuredPeers, node.peersResolved = transport.Peers(), true
	}
	switch {
	case len(resolvedAddresses) == 0: // none published any more, or this node is no validator
		transport.SetPeers(node.configuredPeers)
		node.peersResolved = false
	case complete:
		transport.SetPeers(resolvedAddresses)
	default:
		peers := append([][]string(nil), node.configuredPeers...)
		for _, gossipURLs := range resolvedAddresses {
			if !slices.ContainsFunc(peers, func(peer []string) bool { return slices.Equal(peer, gossipURLs) }) {
				peers = append(peers, gossipURLs)
			}
		}
		transport.SetPeers(peers)
	}
}

// resolvedPeerAddresses is the pure resolution: the gossip URLs of validators of the current set, by
// name, and whether every one of them has published an IP address on chain. When every one has, they
// are this node's Hypernode neighbours among them; otherwise every other validator that has published
// (see resolvePeersFromState). A node whose name is not a validator resolves none. A validator's URLs are one for each of its IP addresses, in the order it
// lists them, the order HTTPTransport tries them in: "http://", the address and the network's gossip
// port, joined by net.JoinHostPort, which puts an IPv6 address in brackets. The ledger takes an address
// only in its one plain form (ledger.CanonicalIPAddress), so HTTPTransport appends a route to the URL as
// it does to a configured peer.
func (node *Node) resolvedPeerAddresses() (resolvedAddresses [][]string, complete bool) {
	currentValidators := node.view.Load().validators
	gossipPort := strconv.Itoa(node.config.Chain.GossipPort)
	gossipURLsByValidatorName := make(map[string][]string)
	var validatorNamesWithAddress []string // in name order, as the accounts are
	for _, account := range node.state.Accounts {
		if len(account.IPAddresses) > 0 && currentValidators.Contains(account.Name) {
			for _, ipAddress := range account.IPAddresses {
				gossipURLsByValidatorName[account.Name] = append(gossipURLsByValidatorName[account.Name], "http://"+net.JoinHostPort(ipAddress, gossipPort))
			}
			validatorNamesWithAddress = append(validatorNamesWithAddress, account.Name)
		}
	}
	if !currentValidators.Contains(node.self) {
		return nil, false // an observer has no place among the validators: it keeps its configured peers
	}
	complete = len(validatorNamesWithAddress) > 0 && len(validatorNamesWithAddress) == len(currentValidators.Validators())
	peerNames := validatorNamesWithAddress
	if complete {
		peerNames = Neighbors(validatorNamesWithAddress, node.self, int(node.state.Parameters.MaxPeers))
	}
	for _, validatorName := range peerNames {
		if validatorName != node.self {
			resolvedAddresses = append(resolvedAddresses, gossipURLsByValidatorName[validatorName])
		}
	}
	return resolvedAddresses, complete
}
