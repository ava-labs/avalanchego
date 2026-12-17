# Firewood for the EVM

## Overview

This package integrates [Firewood](https://github.com/ava-labs/firewood), a Rust-based key-value store optimized for Ethereum state, with the SAE EVM. It provides a `state.Database` backed by Firewood via CGo FFI, replacing the standard Merkle Patricia Trie with Firewood's internal path-based storage.

## Use

`TrieDB` implements `triedb.DBOverride` (acting as `triedb.HashDB` for compatibility) and is passed to `state.NewDatabaseWithConfig` via `Config.BackendConstructor`. The `state.RegisterDatabaseInterceptor` registered in `init()` ensures that any `state.Database` backed by this `TrieDB` uses Firewood's custom trie implementations instead of the standard ones.

```go
cfg := firewood.DefaultConfig(dataDir, log)
db := state.NewDatabaseWithConfig(rawdb.NewMemoryDatabase(), &triedb.Config{
    DBOverride: cfg.BackendConstructor,
})
```

## Rust Memory Management

Firewood's CGo FFI exposes three types of Rust-owned heap objects: `ffi.Revision`, `ffi.Proposal`, and `ffi.Reconstructed`. In most cases, we must rely on Go's garbage collector. If possible, these should be explicitly freed.

Proposals tracked by the `TrieDB` are freed when committed. Any remaining handles (pending/committable proposals, and revisions/reconstructions held by tries) are force-closed on the Rust side by `TrieDB.Close`, which calls `ffi.Close` with `ffi.WithForceCloseHandles()`.

Revisions and reconstructions are, in general, freed via `runtime.AddCleanup`, because the `state.Trie` implementation does not have a `Close` method or anything similar. Outstanding trie references need not be garbage collected before `TrieDB.Close()`, but they are invalid afterward and must not be used. Users must be conscious that holding a `state.Trie` for longer than necessary can easily lead to a memory leak within Firewood.

## Operation Model

### Linear proposal chain only

Unlike `graft/evm/firewood`, which supports an arbitrary DAG of proposals (multiple concurrent children per parent), this implementation **requires a strictly linear chain**: each proposal has at most one child, and that child must eventually be committed. This maps onto the SAE EVM's single-chain, sequential block execution model.

The linear invariant means:

- Any proposal created via `accountTrie.Hash()` will be tracked in `accountTrie.Commit()`, and **must** then be moved to the committable map in `TrieDB.Update`.
- The parent of each new proposal must be either the current committed tip of the Firewood database or the most recent uncommitted proposal in the chain.
- Any revision can have arbitrarily many hashable items (i.e. either `ffi.Reconstructed` or `ffi.Proposal`) built on top of it, but only a single proposal can ever be committed.

### Re-execution on Historical State

Firewood can only propose on top of its most recent revision or a not-yet-committed proposal, so a `state.StateDB` opened at any older root can be read but not hashed. To allow hashing historic state, Firewood has `ffi.Reconstructed`, a Rust-side view that applies a batch on top of an `ffi.Revision` and can be read and hashed, but never committed.

The `state.StateDB` never knows whether it's being used for canonical execution or for an RPC call, so we can't determine which hashable structure to create at construction time. Additionally, the tip state change during use, so it must be updated accordingly at every hash.

Some differences between the proposal and reconstructed implementations:

- **Incremental building** A proposal is rebuilt from the full op list every time the ops grow, whereas a reconstruction can apply the ops added since the last hash. Re-executing many transactions with `IntermediateRoot` between them is therefore comparatively cheap on historical state.
- **`Copy()` semantics** A proposal-backed copy re-proposes from the parent revision on its next hash, because the pending proposal is invalidated when the original commits it. A reconstruction-backed can directly clone the reconstruction, avoiding re-hashing in the future.
- **`state.Trie.Commit` impacts** `state.Trie.Commit` is expected to be paired with `triedb.Database.Update`, as used in `state.StateDB.Commit`. They MUST always be called as a pair, otherwise any future call to either will return an error. Additionally, because these update canonical state, they MUST only be called for canonical execution (i.e. not the RPCs).

## SELFDESTRUCT Handling

Reads never reflect pending writes (see [Why reads aren't safe](#why-reads-arent-safe)); this has particular implications for `SELFDESTRUCT`. The `SELFDESTRUCT` opcode must delete an account's entire storage trie, but `state.StateDB` does not iterate over and individually delete each storage slot — it relies on the trie to handle bulk deletion. Firewood handles this via prefix deletion: `DeleteAccount` issues an `ffi.PrefixDelete(accountKey)`, which atomically removes the account leaf and all storage slots that share the same key prefix. This means:

- No explicit storage-trie iteration is required for self-destructed accounts.
- After a `SELFDESTRUCT`, storage reads return nothing correctly, because the prefix-deleted state is reflected in the proposal produced by the next `Hash()`.
- If storage for a self-destructed account is read *before* the next `Hash()`, the old reader would still show the account's storage — but `state.StateDB` never reads storage for a self-destructed account before committing, so this edge case does not arise.

## Design Decisions

### Why `Commit` commits multiple proposals at once

`TrieDB.Commit(root)` does not commit only the proposal for `root`. It walks back the entire chain of uncommitted ancestor proposals and commits them all in ancestor-first order before committing `root`.
This is required because Firewood enforces strict ancestor ordering: a child proposal cannot be committed before its parent.
The `DeferredCommitInterval` configuration deliberately delays disk commits to batch I/O, allowing multiple blocks' worth of proposals to accumulate before persisting to disk.
This differs from `HashDB`, which synchronously writes all nodes on `Commit()` for the provided state root.
This allows Firewood a performance improvement, but it is recommended that users frequently call `Commit`, as it will not result in faster state growth.

The `TrieDB` will never return an empty proposal, so there will never be ambiguity about which proposal represents `root`, unlike in the historical Firewood TrieDB. There will never be two proposals with the same root, since at minimum, a nonce is incremented.

As a consequence, `Commit` for a single root may queue many proposals to be committed, and thus could be written to disk at any time. Any error from `Commit` should be treated as fatal. `Commit` is not expected to be an expensive operation, since all disk commits are handled asynchronously.

### Why `Reader` is unimplemented (custom trie reader)

`TrieDB.Reader(root)` always returns an error. The `triedb.Backend` interface expects `Reader` to supply node bytes to a generic `trie.Trie`, which then reassembles the Merkle Trie from encoded node data. Firewood does not store state in that format, and the resulting `trie.Trie` created would be nonsensical.

Instead, this package provides custom `accountTrie` and `storageTrie` implementations that read directly from `ffi.Revision` and `ffi.Proposal` objects via flat key-value `Get` calls. This avoids another implementation of a reader-like object, and allows re-using the Firewood API.

### Why reads aren't safe

Unexpectedly perhaps, calling `UpdateAccount` immediately followed by `GetAccount` on the account trie will return the old version of the account. This is because we cannot safely determine where a storage node should be deleted or not quickly. Imagine the following case:

```go
accountTrie := db.OpenTrie(root)
storageTrie := db.OpenStorageTrie(root, addr, accountRoot, accountTrie)
storageTrie.UpdateStorage(addr, key, putVal)
accountTrie.DeleteAccount(addr)

val := storageTrie.GetStorage(addr, key)
```

What is the expected value of `val`? Should it be `nil`, since the account was deleted? Should it be `putVal`, since the storage trie in go-ethereum is a separate struct? Or should it return an error, because an invariant was violated?
The important detail here is that the `state.StateDB` will never read after writing. Maintaining a map of pending writes would cover most cases, but storage reads would also need to check whether the parent account has been prefix-deleted — which is difficult to track without the full trie context. Additionally, if an account is recreated after deletion, a naive pending-writes map could not determine whether storage should be considered deleted when read later. Even worse, if an account is deleted by the `state.StateDB`, the corresponding storages will never be explicitly deleted from the storage trie, so we have to rely on prefix deletions.

For all these caveats, the only logical conclusion for compatibility is that the implementation of `state.Trie` must only guarantee that the `state.StateDB` functions correctly. Since it will not read after writing until `state.StateDB.IntermediateRoot` is called, we can rely on reading from an actual proposal/revision.

### Relation to the snapshot

The go-ethereum `snapshot.Tree` allows fast reads for HashDB by avoiding loading all intermediate merkle nodes into the trie by storing a flattened K/V layer. The `state.StateDB` allows configuring parallel prefetchers to load the data in asynchronously for faster hashing later. In Firewood, there is little benefit to this optimization due to the path-based storage scheme, and avoids the need to have a concurrent-safe trie, an iterator, and divorcing the storage trie from the account trie. Because these all complicate the implementation with no performance benefit, the snapshot is NOT supported with Firewood.

## Migrating from HashDB

A pruning node that already has HashDB state can switch to Firewood without re-syncing. Set `"state-scheme": "firewood"` and restart. The node migrates its state before it starts, which can take hours on mainnet.

The migration is `saedb.PrepareDB` (`vms/evm/saedb/prepare.go` and `migrate.go`). Every harness calls it before anything opens the trie database, including before genesis is written:

- `sae.SinceGenesis`, first in `Initialize`;
- the C-Chain, right after the genesis block is written and before state sync or the trie database is set up.
- L1s, right after the genesis block is written and before the trie database is set up.

Because the migration runs first, the rest of startup sees an ordinary Firewood database. SAE recovery needs no migration-specific code.

### What `PrepareDB` does

| Scheme | State on disk | Action |
|---|---|---|
| hash | migration marker is *copied* or *done* | refuse to start (`ErrMigratedToFirewood`) |
| hash | anything else | nothing |
| firewood | marker is *done* | nothing |
| firewood | marker is *copied* | resume deleting HashDB state |
| firewood | no genesis block (fresh database) | nothing |
| firewood | no HashDB state (no snapshot root and no genesis trie node) | nothing |
| firewood | HashDB state and an archival config or `PruningDisabled` marker | refuse to start (`ErrMigrateArchival`) |
| firewood | HashDB state and a non-empty Firewood database | refuse to start (`ErrFirewoodNotEmpty`) |
| firewood | HashDB state, only genesis accepted | delete HashDB state; genesis is then written to Firewood as usual |
| firewood | HashDB state, blocks accepted | copy, verify, then delete HashDB state |

The copy works as follows:

1. Find the state root to copy. In SAE, a header's `Root` is the state root that the block settles, and a pruning HashDB only commits settled roots. So walk the canonical headers down from the last-accepted block and take the first `Root` whose trie node is in HashDB. SAE recovery later finds the same root and re-executes the blocks after it.
2. Load the snapshot at that root. If the snapshot doesn't match (e.g. after an unclean shutdown), it is regenerated **synchronously**. On mainnet this can take hours.
3. Write every account (full RLP) and storage slot (RLP) from the snapshot into Firewood in batches. These are the same keys and values that the Firewood `TrieDB` writes.
4. Close and reopen Firewood, then require its root to equal the HashDB root. On a mismatch the node fails to start and the HashDB state is untouched.
5. Delete the snapshot (data and metadata) and every 32-byte key (HashDB trie nodes). Contract code and all other data are kept.

### Conditions

- **Only pruning nodes can migrate.** Only a single state is copied, so archival history can't be preserved. The migration refuses an archival config, and any database that was ever run without pruning (the `PruningDisabled` marker), even if `allow-missing-tries` was set.
- **Existing Firewood state is never discarded.** If both HashDB state and a non-empty Firewood database exist, it isn't clear which is current, so the operator must delete one of them. The only exception is a partial copy from an interrupted migration.
- **State sync doesn't interfere.** SAE only state-syncs a node that hasn't accepted any block beyond genesis. A node with only HashDB genesis state has that state deleted, and can then sync into Firewood as a fresh node would.
- **Disk space.** Firewood and HashDB coexist until the copy is verified, so plan for roughly one extra copy of the state.

### Crash safety and reverting

Progress is recorded in the key-value database under `SAEFirewoodMigration`. The phases are: not started → copying → copied → done.

- A crash before *copied* restarts the copy from an empty Firewood database. HashDB is untouched.
- A crash after *copied* resumes deleting the HashDB state, which is idempotent.
- Before *copied*, switching back to `"state-scheme": "hash"` is safe: the HashDB state is intact and the partial Firewood copy is redone on the next attempt.
- From *copied* on, the hash scheme is refused (`ErrMigratedToFirewood`). Going back to HashDB requires re-syncing.

### Additional testing required

The unit tests cover small states, every row of the table above, interrupted phases, and end-to-end restarts through `sae.SinceGenesis`. Before production use, the following still needs to be done:

- Full Fuji and mainnet migrations. Measure wall time, peak disk usage and memory. Tune `migrationBatchOps` and confirm that the Firewood root matches the HashDB root.
- Kill (`SIGKILL`) the node during each phase: snapshot regeneration, copy, Firewood flush, and HashDB deletion. Check that every restart converges.
- Run a migration after an unclean shutdown, which forces snapshot regeneration, and one with `snapshot-cache: 0`.
- Measure how much space is reclaimed after deleting the trie nodes, and whether an explicit compaction is needed.
- Audit older coreth databases under the C-Chain `ethdb` prefix to confirm that no key other than a HashDB trie node is exactly 32 bytes long.
- Confirm on real databases that the header walk finds the root that recovery would otherwise use, including after an unclean shutdown where only an older commit is on disk.
- After migration, spot-check state against a HashDB node via RPC (`eth_getBalance`, `eth_getStorageAt`, `eth_getCode`), and serve state sync to a peer.
- Any new harness MUST call `saedb.PrepareDB` before writing genesis. Writing genesis to an empty Firewood database first would rewrite the head block markers.
