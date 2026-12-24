# MerkleSync E2E

## Overview

This package provides a standalone end-to-end validation harness for C-Chain state sync bootstrap.
It defaults to the hashdb sync path (`--state-scheme=hash`) and can also run Firewood/MerkleSync
with `--state-scheme=firewood`.

It is intentionally separate from the shared `tests/e2e` suite. The goal is to provide targeted,
reviewable coverage for MerkleSync-specific bootstrap behavior without coupling this slower,
specialized flow into the general e2e matrix.

Run it locally with:

```bash
task tests:merkle-sync:e2e -- --min-bootstrap-height=300 --target-bytes=10485760
```

CI runs one job per state scheme:

```bash
./scripts/run_task.sh tests:merkle-sync:e2e-ci           # hash scheme (the default)
./scripts/run_task.sh tests:merkle-sync:e2e-ci-firewood  # firewood scheme
```

The CI entrypoints differ from the local `e2e` task in that they use a race-built Bazel avalanchego
binary. They run as the `merkle-sync-hash` and `merkle-sync-firewood` entries of the `monitored`
matrix in `.github/workflows/bazel.yml` so a regression in either sync path is attributable on its own.

## What this validates

The harness is meant to prove more than "a new node became healthy."

A successful run should demonstrate all of the following:
- the bootstrap node selected state sync rather than skipping it, and synced the expected summary
- the selected scheme's sync path actually ran (Firewood/MerkleSync, or the hashdb leaf-sync path)
- code sync was exercised
- heuristic block-sync/backfill activity was exercised
- post-bootstrap RPC checks confirm expected code, storage, and balance state

## Workload shape

The generated workload is intentionally mixed so the final synced state is nontrivial:
- deploys contracts
- performs trie/storage writes
- modifies existing storage
- issues plain transfers
- issues a C→X export so the atomic trie is non-empty

Current limitation:
- the C→X export currently improves realism/coverage only; this harness does not yet make
  dedicated post-bootstrap atomic-trie assertions

By default, the harness uses both:
- a minimum block-height threshold
- a measured data-growth threshold

The size threshold can be disabled by setting `--target-bytes=0`.

This helps ensure the bootstrap target contains enough history and state to make MerkleSync
validation meaningful.

The size threshold measures growth of the shared state paths:
- `db/`
- `chainData/`

It does not measure the total node directory size.

## Topology and lifecycle

The harness uses a two-phase tmpnet lifecycle:

1. start one validator for state generation
2. generate workload until thresholds are reached
3. stop that validator
4. copy only shared state (`db/`, `chainData/`) to the second validator
5. start the final serving validator topology
6. force enough post-restart blocks to cross a fresh summary boundary and record the refreshed summary height
7. start a fresh ephemeral bootstrap node and validate bootstrap

Important notes:
- the initial generation phase temporarily disables sybil protection on the single generation node so
  a one-node tmpnet can produce the required state and history
- before bootstrap validation, the final serving topology is restarted without that override so the
  bootstrap node validates against the intended serving network shape
- only shared execution/state data is copied between validators
- node-specific identity/runtime files are intentionally not copied

## Evidence sources

Bootstrap correctness is validated from multiple sources.

### Post-bootstrap RPC checks
The harness verifies:
- deployed contract bytecode exists
- selected storage values match expected final state
- transfer recipient balance matches the generated workload

### Metrics
The C-Chain (`vms/evm/imp/cchain`) implements state sync in `vms/evm/imp/cchain/statesync`, over the SAE
handler in `vms/evm/statesync`. It syncs both schemes: `hash` as HashDB leaves over `vms/evm/statesync`,
and `firewood` as range proofs over `database/merkle/sync`, committed straight into the Firewood
database the VM then opens.

The harness observes the sync only through metrics every node already reports on `/ext/metrics`.

**Requests.** The C-Chain's p2p network counts the messages it handles per sync protocol:

```text
avalanche_evm_p2p_network_msg_count{chain="C",handlerID="3",op="app_response"} 31
```

A node counts `app_request` for each request it serves and `app_response` for each of its own
requests that a peer answered. `handlerID` is the protocol's `network/p2p` handler ID:

| Protocol | Handler ID |
|---|---|
| `firewood` state (range proofs) | `p2p.FirewoodProofHandlerID` |
| `hash` state (leaves) | `p2p.EVMLeafRequestHandlerID` |
| code | `p2p.EVMCodeRequestHandlerID` |
| block backfill | `p2p.EVMBlockRequestHandlerID` |

The harness asserts that the bootstrap node received state responses over the requested scheme's
protocol (`newStateSchemeConfig` selects it), and that the serving nodes, between them, served
state, code and block requests.

**Synced height.** The snowman engine reports the blocks it accepts:

```text
avalanche_snowman_last_accepted_height{chain="C"}  320
avalanche_snowman_bs_accepted{chain="C"}           0
avalanche_snowman_blks_accepted_count{chain="C"}   0
```

Every block above the height the engine started from was accepted either by bootstrapping
(`bs_accepted`) or by consensus (`blks_accepted_count`), so the starting height is
`last_accepted_height - bs_accepted - blks_accepted_count`. That is the height of the summary the
node state synced to, or 0 if it bootstrapped from genesis.

The harness asserts that:
- the node reports healthy, so it finished the whole bootstrap path
- the synced height is at or above the refreshed summary height the harness forced before starting
  the bootstrap node, and is a multiple of the commit interval. This proves *which* summary was
  synced, and rules out the disabled, never-offered, declined and failed outcomes that would
  otherwise leave the harness validating a plain bootstrap

`--restart-during-sync` treats a sync as in progress once the node has received state responses and
until its engine handles its first `accepted_frontier` message
(`avalanche_handler_messages{chain="C",op="accepted_frontier"}`), which opens the bootstrapping that
follows state sync. The run fails if the node becomes healthy without the harness having caught a
sync to interrupt.

This replaces the earlier approaches of grepping `logs/C.log` for syncer names and of decoding the
VM's health details: the metrics API is uniform across chains and pollable at any frequency.
`logs/C.log` remains the place to look when diagnosing a failure.

### Reported duration

The harness reports `bootstrapDuration`: from starting the node to it first reporting healthy,
measured directly by the harness. This covers node startup and the bootstrapping that follows the
sync as well as the sync itself.

## Configuration knobs

Useful flags include:
- `--target-bytes` (set to `0` to disable the size threshold)
- `--min-bootstrap-height`
- `--batch-size`
- `--writes-per-tx`
- `--load-write-slots`
- `--load-modify-slots`
- `--state-sync-commit-interval`
- `--state-scheme`

These exist to help local iteration and future fixture generation.

State-scheme note:
- `--state-scheme` accepts `hash` (default) or `firewood`, and applies to the serving nodes and the
  bootstrap node alike
- scheme-specific chain configuration lives in one place (`newStateSchemeConfig` in `main.go`), which
  also carries the scheme's expected sync evidence; `hash` keeps the default snapshot cache so
  serving nodes can answer leafs requests from their snapshots
- `firewood` serves range proofs from the revisions Firewood keeps in memory (`state-history`), so a
  summary is only syncable for that many blocks after it is committed. The harness requires
  `--state-sync-commit-interval` to stay below that value
- run the Firewood/MerkleSync variant with:
  `task tests:merkle-sync:e2e -- --state-scheme=firewood`

The C-Chain always offers to sync what it is given and takes its summary heights from
`commit-interval`, so `--state-sync-commit-interval` sets `commit-interval` on every node and the
number of blocks forced after the serving restart.

Two C-Chain behaviours the harness has to accommodate:
- **explicit gas limits.** The SAE C-Chain never sets `rpc.Config.GasCap`, so libevm's estimator
  falls back to `MaxUint64/2` as its ceiling and `eth_estimateGas` can return a limit the mempool
  rejects with `exceeds block gas limit`. Every transaction the harness issues therefore carries an
  explicit gas limit sized to its work rather than an estimate; `requireGasLimitsFitBlock` checks the
  largest against the chain's own block gas limit before the workload starts. SAE also charges at
  least `ceil(gasLimit/params.Lambda)`, so over-provisioning a limit costs real block space.
- **asynchronous execution.** SAE executes blocks asynchronously and streams receipts per
  transaction, while the RPC resolves `latest` to the last *fully executed* block. A receipt
  therefore does not imply the deployed code is readable at `latest`, so the harness polls for it
  (`awaitDeployed`) instead of using `bind.WaitDeployed`.

Maintenance note:
- this harness relies on the specific metric names described above, and re-declares them rather than
  importing them, so a rename fails this test loudly
- if tmpnet, the p2p network metrics or the snowman engine metrics change, the evidence checks in
  this harness may need to be updated even when the underlying bootstrap behavior is still correct

### Chained state sync

After the bootstrap node has synced and been validated, it stays up to serve a
**second** fresh node, which is pinned to state sync from it alone. This
proves that a node that initialized via state sync can itself serve a full
state sync: for Firewood, that a database built from range proofs serves range
proofs.

The pinning needs two layers, because summaries and sync data travel over
different planes:

- the `state-sync-ids`/`state-sync-ips` **node flags** replace the snowman
  syncer's summary beacons (`snow/engine/snowman/syncer/config.go`), so the
  summary frontier and its acceptance vote come from the state-synced node
  alone; a non-validator works because the node manually tracks the given IP
- the `state-sync-ids` **C-Chain config key** restricts the data plane: the
  C-Chain limits its sync `PeerTracker` to the listed peers
  (`vms/evm/imp/cchain/config.go`), so the state, code, and block requests hit
  the state-synced node alone

The validators stay up on their executed state throughout: they no longer serve
any part of the second sync, but the post-sync snowman bootstrapping and
consensus still need them. The serving-side request metrics for this scenario
are therefore read from the state-synced node, not the validators. Sync chain:
the generation node executes → the bootstrap node state syncs from the
validators → the chained node state syncs from the bootstrap node only.

## Current limitations

This harness currently generates state from scratch during the run.
That is slower than an archive-backed restore flow, but it provides a trustworthy baseline for
validation.

## Related files

- `tests/msync/main/main.go`
- `tests/msync/main/BUILD.bazel`
- `tests/msync/Taskfile.yml`
- `tests/Taskfile.yml`
- `Taskfile.yml`
- `.github/workflows/bazel.yml`
- `.review-briefs/merkle-sync-e2e.md`

Implementation note:
- `plans/msync-e2e.md` contains implementation scaffolding/background and is not the durable
  maintenance documentation for this harness
