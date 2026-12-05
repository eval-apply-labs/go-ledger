# TODO

The port is complete (names, pay-by-name, the self-describing peer DNS, ⅔ governance), and Phase 2
of the post-eMudhra review is built: ML-DSA-65, names as the identity, registration at a bank, key
and bank changes, the freeze, the ⅔ name action, the signature record and the idle chain (see
[`findings_20261027.md`](findings_20261027.md)). Phase 3, the network split and pigeon mode, is
built too, and so is Phase 4: the signer, the name service's zone file and TLS keys, and a joiner
that trusts no single peer. The owner's decisions are in `review/phase2_spec.md` §12,
`review/phase3_spec.md` §13 and `review/phase4_spec.md` §9. None of the below blocks a testnet; it
is the honest remaining work, roughly by priority.

## Build

- [x] **Adversarial, Jepsen-style consensus test harness.** Two tiers, both green under `-race`:
      - `consensus/sim_test.go`: a deterministic driver-level simulator on a virtual clock (the
        driver is a pure state machine, so the whole network runs on one thread with one seeded
        random source; a failing seed replays exactly). Scenarios: agreement and liveness under
        delay, reorder and clock skew, agreement under message loss, and agreement with evidence
        against a double-signing validator. Scale it with `GOLEDGER_SIM_SEED_FACTOR`.
      - `node/chaos_test.go`: the real stack (event loop, pools, governance, the freeze, snapshots
        and catch-up) under a fault-injecting transport (loss, duplication, reorder, partitions)
        plus byzantine agents holding real keys. Two invariants hold throughout: no fork (one block
        hash per committed height) and no silent minting. Scenarios include a minority partition,
        catch-up by verified checkpoints, a double-signer frozen without a fork, the governance
        value-cycle replay staying inert, dynamic admission, and a random soak
        (`GOLEDGER_CHAOS_SOAK_SECONDS`, `GOLEDGER_CHAOS_SEED` to replay). Skipped under `-short`.

      It found a liveness gap, never a safety one: with no vote re-gossip, a partition that left
      no side above ⅔ froze for good. Vote re-gossip fixed it (below).
- [x] **Phase 3: the network split and pigeon mode.** Built on 2026-11-01, as a new genesis
      ([`review/phase3_spec.md`](review/phase3_spec.md)). The single Go program stays the testing
      setup, and deployment is containers that can live on separate machines, one per area of the
      docs ([`docs/README.md`](docs/README.md)):
      - the **engine** (`cmd/server`) serves a gossip port and an operator port. The gossip port
        lets in only the current validators' IP addresses, read from the chain, but for its own
        and loopback ones, and the config's `allow` entries, in the engine's own process. The
        operator port is never published;
      - every name may publish a public address and up to 4 IP addresses, and the genesis fixes one
        gossip port for the network;
      - the engine writes a public folder, and the **fetcher** (`cmd/fetcher`) serves it and the
        record files behind a CDN (a complete record unit as a file the CDN keeps for good), and
        passes payments, updates and name requests on, under a global cap;
      - pigeon mode: bundles exported and imported on the operator port, carried checkpoints, the
        slow-down switch (`minimumStepTimeoutMs`), the public bundle as a second path, and the
        wallet's payment saved as text and checkpoint from a file;
      - the images and the compose file (`deploy/`), and the quickstart (below).

      See [`docs/operating-a-network.md`](docs/operating-a-network.md).
- [x] **Phase 4: the signer, the name service and the joiner.** Built on 2026-11-02 and
      2026-11-03, as a new genesis ([`review/phase4_spec.md`](review/phase4_spec.md)):
      - the **signer** (`cmd/signer`), the fourth container: it holds the bank's one key, sealed at
        rest, and signs for the bank's own programs, each a client with its own secret and its own
        list of domains, over `POST /sign` with an HMAC. It gives each slot (a vote's height, round
        and type, a proposal's height and round) one signature, written and fsynced to its sign log
        before it signs, refuses a second, different one, and writes every signature and refusal to
        an audit log. Each bank lists its clients' domains; the spec's layout gives a desk only
        `registration`, `name-request-bank` and `freeze`, so a stolen desk terminal can co-sign but
        never vote. The engine and a bank's wallet sign through it, or with a key of their own;
      - the **name service**: TLS key records on chain, a zone file any DNS server loads
        (`hdls/zone`), the lookup from an IP address to the names that list it, the flood's senders
        named in the fetcher's log, and a wallet that takes a bank's web server only with one of the
        bank's TLS keys;
      - the **joiner**: every checkpoint needs more than ⅔ of the frame the node trusts; each block
        names the next set (`NextValidatorsHash`), so a node walks from frame to frame; catch-up
        asks every validator; the fork alarm and the divergence alarm halt the node; and a seated
        node is confirmed by its own precommit in a commit.

      See [`docs/signature.md`](docs/signature.md), [`docs/consensus.md`](docs/consensus.md) and
      [`docs/governance.md`](docs/governance.md#names-as-a-name-service).
- [ ] **Hardware for the key.** The signer keeps the key off the engine and the wallet, sealed at
      rest, but `crypto/mldsa` holds the expanded key in the signer's memory while it runs. Keeping
      it off a running machine needs a TPM, an HSM or a smartcard, and libraries outside the
      standard library. The signer is where one would plug in.
- [ ] **Known limits**, listed in
      [`findings_20261027.md`](findings_20261027.md#not-fixed-or-not-covered): heavy message loss
      can strand a node until it catches up; losing the sign log is only partly covered; a joiner
      trusts its first frame, the genesis or the snapshot its bank seeds it with, though no single
      peer after it, and a fork two or more heights ahead can go unseen on a busy chain; a walk can
      stop at a large drift of power with no change of names or keys; the signer's slot memory and
      its audit log; the zone file's limits in BIND and in DANE.
- [ ] **Ledger archive, a history node off the lean validators.** A node keeps no payments: only the
      current state, the last block's header and commit, and the signature record (who signed each
      block for `retainBlocks` heights, and every governance certificate and double-sign proof for
      good). Some questions need more: *whose balance moved in the block where supply jumped? is one
      account's funded, signed payments consistently never landing (soft censorship)?* An archive
      node, a separate program on a machine with real disk, would keep what the validators discard:
      it observes the committed blocks, each with its ⅔ commit, so it cannot invent a past no quorum
      signed, and keeps every block's content.
    - Shape: its own module (like `ui/`) or a `cmd/historian`, so it can use whatever storage it
      needs without touching the zero-dependency core.
    - What it answers: supply over time; per-account history; validator-set and delegated-stake
      concentration over time; censorship. The signature record already answers who signed each
      block and which certificates were voted; the archive adds the payments.
    - The tension: an archive rebuilds the permanent record of payments the design avoids. So it
      stays opt-in and off to the side.
- [x] **The rest of the name service.** Built in Phase 4
      ([`docs/governance.md`](docs/governance.md#names-as-a-name-service)):
    - In place of a DNS gateway, the engine writes a zone file, `hdls/zone`, that any DNS server
      loads: no DNS code in Go, and the DNS servers are run by people who run DNS.
    - TLS key records: a name lists up to two hashes of its web server's keys, signed by its own
      key, published in the zone as TLSA records. A wallet takes a bank's web server only with one
      of them. The payment key stays off the web server. Browsers accept neither DANE nor such
      records for websites today, so this serves custom clients first.
- [ ] **What the name service leaves out.** DNSSEC: the engine does not sign the zone, and a TLSA
      record counts for a DANE client only in a signed zone; an operator signs it with their own
      tools. TLS on the gossip port: TLS key records make it possible later. Whether to keep the
      TLSA records in the zone at all is an open question for the owner: a record under
      `_443._tcp.<name>.<zone>` speaks for that host name, whose address records are the name's IP
      addresses, a validator's gossip addresses, not necessarily its web server's.
- [ ] **A proposer flooding its own round.** `onProposal` checks a proposal's signature (step 5 of
      spec 4.11) before its block hash (step 6), so only the round's proposer, with its own key, can
      make a node hash a block. But that proposer can re-send its genuine signature with a body it
      did not sign, again and again. Such a copy is not authentic, so it does not count towards
      `maxInvalidProposals`: if it did, anyone replaying the signature could close the round on the
      genuine proposal. Each copy costs a node the signature check, 5.7 ms with the composite, and
      the block hash. On the development machine `ledger.BlockHash` takes about 0.01 ms for a block
      of one payment, 90 ms for the largest honest block the bounds allow, and 610 ms for a hostile
      8 MiB body: one payment whose comment is all `<`, which `ContentHash`'s JSON writes as six bytes
      each. `TestProposalLabelledWithOldHeightCannotReplayPayments` re-sends such a copy every 50 ms;
      at every 5 ms the honest messages queued behind the copies and the height took 16 to 61 s.
      Checking the hash first was measured and turned down on 2026-12-05: any gossip peer could then
      cost a node the hostile hash under a made-up signature. Candidate fixes:
      - remember the signature verified for each round, so a re-sent copy costs only its body's hash;
      - make a block whose content marshals past `MaxProposalBytes` invalid, and stop marshalling
        there, so the hostile hash costs about 0.1 s. No honest proposer's block comes near that,
        but today the content bound is proposer policy, not a validity rule, so this one changes
        consensus.
- [ ] **The wallet's link to its bank's web server rests on a classical TLS key.** The ledger's
      signatures need ML-DSA-65 and SLH-DSA both broken, but a wallet reaches its bank's web server
      over TLS. It checks the server's key against the hashes the bank lists on chain
      (`ui/tlspin.go`), or, before it has verified a state, by certificate authority. Those keys, and
      the authorities', are ECDSA, RSA or Ed25519 today. So whoever breaks elliptic curves or RSA (a
      large quantum computer, or an ordinary one if P = BQP and the algorithm is practical) can pose
      as the web server. It still cannot sign a payment, or make the wallet believe a state its pin
      did not sign. But it can drop the wallet's payments, withhold newer states, and, at a first use
      without a `.trust` file, pin the wallet to a network of its own. Candidate fixes:
      - the web server proves itself with a key of the network's scheme (the bank's, or one the bank
        signs), over a value exported from the TLS session (RFC 8446, section 7.5), so the TLS key
        stops mattering;
      - post-quantum TLS certificates, once TLS stacks and CDNs take them.

      Secrecy is a separate question: Go's TLS client offers the hybrid post-quantum key exchange
      X25519MLKEM768 by default, and gets it where the server supports it.

## Follow-ups from the external review (2026-08-02, see `review/` and `findings.md`)

- [x] **C2: stake to `int64` voting power.** Power saturates at `consensus.MaxValidatorPower`
      (2^40), enforced in `consensus.NewValidatorSet`, the one choke point for both modes, with an
      `IsInt64` guard in `ledger.ValidatorRule.SetFor`. Pinned by `TestValidatorSetSaturatesPower`
      and `TestDynamicSetSaturatesHugeStake`. Since code note C4, `ledger.ValidateGenesis` refuses a
      static power above the cap instead of cutting it down
      (`TestGenesisRefusesWhatNoLedgerCouldHold`).
- [x] **C7: HTTP server timeouts.** `cmd/server/main.go` sets read, write and idle timeouts. Rate
      limiting and authentication (#10) are the deployment's since Phase 3: the gossip routes are
      behind the allow list, the public face behind a CDN, which limits each client, and the
      fetcher's global cap; the operator port has neither, and is never published.
- [x] **G6, G7, G8: untested consensus paths.** `TestDriverPOLUnlockReleasesLock`,
      `TestDriverBrokenSignerDropsVoteQuietly` (a test scheme whose keys cannot sign) and
      `TestDriverRejectsFarFutureAndNegativeRounds`.
- [x] **C5: deterministic pending-governance selection.** `pendingParameterChange` and
      `pendingReassignment` scan sorted keys.
- [x] **C8, C11: invariants documented where they live.** The backup goroutine's lifetime and the
      NFS caveat at `saveSnapshot`; the fresh-accumulator note on `ValidatorRule.SetFor`.
- [x] **CI: chaos-test deadline slack.** `GOLEDGER_CHAOS_SLACK` stretches the integration tests'
      deadlines (`testTimeSlack` in `node/sync_test.go`); CI sets it to 4.
- [x] **CI: the race suite in three jobs.** With the three-scheme composite, `node` and `consensus`
      each take a 4-CPU runner for 6 to 8 minutes under `-race`; CI runs them and the rest side by
      side, with `-timeout 30m`. The slack also stretches the second-path tests' consensus timers and
      the chaos test's 4 s window, which it did not.

Earlier deferrals (tracked in `findings.md`): the height in `LedgerState` (#7) and `ApplyBlock`
returning a reason instead of a bool (#26) are done in Phase 2. Rate limiting and authentication on
the open endpoints (#10) are answered by the deployment in Phase 3, as above. The gossip port has
no TLS: every message on it is signed, and nothing on it is secret.

## External (not code)

- [ ] **Independent human audit**: the real gate before significant value rides on it. An LLM review
      is an input, not a substitute for expert human eyes on the consensus code.

## Housekeeping

- [x] **Origins URL.** `README.md` (Origins) points at the upstream Java project.
- [x] **Deployment.** `deploy/Dockerfile` builds the engine, the fetcher and `keygen` into one
      image, `deploy/ui.Dockerfile` the wallet into another, and `deploy/compose.yaml` runs the
      quickstart (Phase 3). No systemd unit is written.
- [x] **Screenshots.** `docs/wallet.png` and `docs/admin.png` were retaken from `make demo` on
      2026-10-31, and `README.md` shows them again.
- [ ] **Test messages.** A few test failure messages open with an upper-case scenario label
      (`FORK:` in `consensus/sim_test.go` and `node/restart_test.go`, `REPLAY LANDED:` in
      `node/chaos_test.go`); write them as plain sentences.

> The original Java implementation is out of scope and stays as it is.

## Small and optional refinements

- [x] **The lost-sign-log wait at every height.** A validator back without its sign log waited one
      re-gossip interval only at the height it started at, so from a snapshot below the last height
      it voted in it could catch up or commit into that height and double-sign. Now it waits, two
      re-gossip intervals, or twice the slow-down switch when that is longer
      (`Node.ownSignaturesWait`, since the Phase 3 review's B2), at every height it may have signed
      at (`Node.waitForOwnSignatures`): the one it starts at; each later one it commits into, up to
      the highest at which a vote or proposal of its own, verified under its key, comes back to it
      (`Node.noteOwnSignature`); and the network's height, which a catch-up from those takes it to.
      It keeps no vote of its own for a later height: the wait there brings it back. While it waits
      its sign log stays below the height, so a restart then waits too, and it takes back its own
      proposal of any round up to 256; its first new sign log at a height holds what it took back,
      and once it has a log, the log keeps the bound, so later restarts keep both; a start timer
      starts only the height it was armed for. The wait is best effort, by timing. Found by the
      hardening check of 2026-10-31; the independent check and its recheck added the rest. Tests,
      in `node/restart_test.go`:
      `TestValidatorBackWithoutItsSignLogWaitsAtTheHeightItCatchesUpTo`,
      `TestValidatorBackWithoutItsSignLogResumesItsProposalAfterACatchUp`,
      `TestValidatorBackWithoutItsSignLogWaitsAtTheHeightItCommitsInto`,
      `TestValidatorBackWithoutItsSignLogStillWaitsAfterAnotherRestart`,
      `TestValidatorBackWithoutItsSignLogNeverLowersItsBound`,
      `TestValidatorBackWithoutItsSignLogTakesBackItsProposalOfAnyRound`,
      `TestValidatorBackWithoutItsSignLogResendsItsProposalOfRoundTwo`,
      `TestValidatorBackWithoutItsSignLogLogsWhatItTookBack`,
      `TestValidatorBackWithoutItsSignLogKeepsABoundNotedDuringALaterWait`,
      `TestValidatorBackWithoutItsSignLogKeepsItsBoundThroughRestartsDuringAWait`,
      `TestValidatorBackWithoutItsSignLogWaitsTwoReGossipIntervals`,
      `TestValidatorBackWithoutItsSignLogTakesBackOnlyItsOwnProposalsOfLaterRounds`, and
      `TestSignLogOfANodeThatNeverLostItHoldsNoBound`; in `node/pigeon_test.go`, with the switch on,
      `TestPigeonValidatorWithoutItsSignLogWaitsForTheNextCarry`.
- [x] **A four-validator quickstart.** `make quickstart` makes the keys, a genesis file and four
      node configs with `cmd/quickstart`, a small Go program, and runs four banks on one machine,
      each an engine and a fetcher, with Docker Compose or Podman (`deploy/compose.yaml`).
      `make quickstart-clean` removes them. See
      [`docs/operating-a-network.md`](docs/operating-a-network.md#four-banks-on-one-machine-the-quickstart).
- [x] **Vote re-gossip.** While a node runs a height, it re-sends the height's votes and the current
      round's proposal every `stepTimeoutMs` in force (`Node.reGossipLoop`), so a merged partition
      re-exchanges what each side held. Tests: `TestChaos2x2PartitionFreezesThenRecovers`,
      `TestChaosLostProposalRecoversViaReGossip`. An idle node re-gossips nothing.
- [x] **Post-quantum signing.** ML-DSA-65 from Go's `crypto/mldsa` was the only scheme since the
      Phase 2 genesis. Changing the scheme again means a new genesis (see
      [`docs/operating-a-network.md`](docs/operating-a-network.md#starting-a-new-network)).
- [x] **No two broken schemes forge a signature.** The scheme is the composite of ML-DSA-65, Ed25519
      and SLH-DSA-SHAKE-128f (`signing/composite.go`): every signature needs all three, so a break of
      lattices, of elliptic curves, or of Go's crypto packages forges nothing. SLH-DSA is a copy of
      circl's (`signing/internal/`), checked against NIST's vectors, and the byte bounds follow the
      signature size (`ledger.CertificateCapacity`). Tests: `TestCompositeStandsWhileAnyTwoComponentsAreBroken`,
      `TestTheBoundsFitACertificateOfCertificateCapacity`. Needs a new genesis.
- [ ] Take Go's own SLH-DSA once the standard library has one, as a check on the copy, or in its place
      if the copy's independence from Go's crypto packages matters less than tracking upstream.
- [x] **Consensus-state write-ahead log**, done as the sign log (`<snapshotPath>.votes`): each own
      vote and proposal is on disk before it is counted or sent, and a restart resumes from it.
- [ ] Targeted "whisper" relay: gossip floods every peer. A point-to-point relay would use less
      bandwidth, if that ever matters.
- [ ] The snapshot write: on a node with `snapshotPath`, every commit and catch-up marshals the
      whole checkpoint (about 2.9 KB per account) and writes and fsyncs it on the event loop. With a
      `publicPath`, the loop also makes the public folder's checkpoint and account list, each about
      as large, at every commit; their writes already run off the loop. Move the work off the loop,
      or make it incremental, before a network grows large (the checkpoint's size:
      `review/phase2_spec.md` §9.2 and §12 Q18; the public folder's: `review/phase3_spec.md` §6.1).
- [ ] More governable values: ten parameters are governed. The steps to govern another are in
      [`docs/governance.md`](docs/governance.md#extending-it); it needs a new genesis.
