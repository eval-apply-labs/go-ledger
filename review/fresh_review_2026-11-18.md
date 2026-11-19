# Fresh review, 2026-11-18

A second model read the docs and then the code of Phase 4 (`63ae580`), with two independent reviewers
on the wallet and on the HTTP edge. It is an input, as every review here is, and no substitute for a
human audit. Each finding was confirmed by a test unless marked *reasoned*. `go1.27.3 linux/amd64`.

## Fixed on the branch `fable-review`

| # | Finding | Fix | Test |
|---|---|---|---|
| 1 | **A small answer decoded to gigabytes.** A fetched checkpoint was bounded at 64 MiB of JSON, not in elements, and the clients took gzip: 131 KB of `{}` votes decoded to 22 million votes and 6.9 GB. Every node asks every validator's public address every 3 s, so one validator, a CDN or anyone on a plain-HTTP path could do it. | `node.BoundedJSON` bounds a body's values by its bytes (`node/jsonbound.go`), at every decode of a body someone else wrote, in the node and the wallet; no client asks for compression. | `node/jsonbound_test.go` |
| 2 | **One validator could silence all gossip.** Peers came from the chain only while every validator listed an IP address; one update clearing its own left every validator on its configured peers, which a bank's config need not list. | While a validator has no address, the peers are the configured ones and every validator that has published (`node/peerdns.go`). | `TestAValidatorClearingItsAddressesLeavesTheOthersTheirPeers` |
| 3 | **Signed governance votes never lapsed.** A vote bound the governance sequence only, so votes signed and set aside stayed valid until some other action moved the sequence. | Both certificates carry `LastBlockID`, which every vote signs; a block past it is invalid. **New genesis.** The admin page drafts it and takes a typed one. | `TestGovernanceCertificatesLapseAfterTheirLastBlock`, `TestDraftsNameTheTypedLastBlock` |
| 4 | **A floating-point root in a validity rule.** `ledger.GroupParameters` took roots with `math.Pow` and rounded up: the cube root of 125 came out above 5, so the group was 6, and the result one rounding step from flipping on another machine. A parameter change is valid only if its step timeout covers the dimension. (The disagreement between machines is *reasoned*; the wrong root is confirmed.) | Whole-number roots (`ceilingRoot`). | `TestCeilingRootIsExact` |
| 5 | **The wallet's payment counter could be lost.** Its file was written in place, the error dropped, and an unreadable file read as a fresh counter: after a full disk or a crash the wallet named a block twice, the pair of payments that can destroy a balance. | The state is written whole or not at all; a payment whose block is not on disk is not signed; a state file that does not read stops the wallet. | `ui/state_test.go` |
| 6 | **A bank could take or block another bank's TLS pin** by publishing its address with a key of its own. | Only an address one bank alone publishes is pinned. | `TestWalletPinsABanksWebServerByTheChain` |
| 7 | **The fetcher served a file under any query string**, past the CDN's cache. | A request with a query gets 404. | `TestFetcherRefusesEverythingElse` |
| 8 | **The scheme drop-in no longer passed**: under Ed25519 two tests failed on their own premises, a key file fixture of an ML-DSA-65 pair and a form of 3,500 accounts that short keys leave under 10 MB. | The tests follow the scheme's key size. The three drop-ins pass again (`review/_evidence_phase2/scheme-drop-in/*.log`). | `TestKeyFileWrittenByTheWalletStillOpens`, `TestLargeCheckpointFileIsTakenByTheForm` |
| 9 | **Any site could write into the wallet's pages** through `?msg=` and `?err=`, which a link carries. | A page shows them only on the wallet's own redirect (`ownText`). | `TestAPageShowsOnlyTheWalletsOwnText` |
| 10 | **A second click signed a second payment**, for the next block, and so did the form sent again. | The review's form carries a number used once. A send that fails after signing names the block the payment may still clear in. | `TestAReviewSignsOnePayment` |
| 11 | **A page in a browser on a bank's machine could post to the operator port**, which has no allow list and no limit. | The port answers 403 to a request with a browser's mark of a page; the fetcher drops the marks from what it forwards. | `TestOperatorPortRefusesAWebPage`, `TestFetcherSendsTheEngineNoMarkOfAWebPage` |

Docs: the freeze as a limit of safety (a frozen bank leaves the set the ⅔ is counted over), the upgrade
of a release at an agreed height, and the wallet's question to the banks' addresses, which a bank
cannot redirect but does choose.

## Open, for the owner

- **The overdraw ban is a freeze** (owner, 2026-11-19): a block whose payments together overdraw a
  payer stays valid, moves none of them, keeps the balance and freezes the name
  (`ledger.OverdrawingPayers`, `TestLoneOverBalancePaymentNeverEntersABlock`,
  `TestOverdrawNeverFreezesTheLastSeatedName`). An invalid block was the other choice, refused: it
  would make every proposer's care a condition of liveness. **New genesis.**
- **Holder freezes keep no cap** (owner, 2026-11-19): a freeze at once is worth more than the cap,
  and when a third or more of the banks lose their keys the answer is a new genesis.
- Left as they are, with the reason:
  - After a restart the freeze button takes the node's first reported height. A node that lies about
    it can as well drop the freeze, and the page says what became of the freeze either way.
  - No file that holds a secret is checked for its mode. The quickstart writes them 0644 on purpose,
    under a 0700 folder, for the containers' user; a check would refuse its own files.
  - The checkpoint and the account list are marshalled on the loop at every commit: a cost that grows
    with the accounts, to measure before a network of many.
- Not read line by line: `node/record.go`, `node/bundle.go`, the update pool, the tests.
