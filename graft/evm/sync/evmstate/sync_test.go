// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package evmstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/crypto"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/rlp"
	"github.com/ava-labs/libevm/trie"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"

	"github.com/ava-labs/avalanchego/codec"
	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/graft/evm/core/state/snapshot"
	"github.com/ava-labs/avalanchego/graft/evm/customrawdb"
	"github.com/ava-labs/avalanchego/graft/evm/message"
	"github.com/ava-labs/avalanchego/graft/evm/message/messagetest"
	"github.com/ava-labs/avalanchego/graft/evm/sync/client"
	"github.com/ava-labs/avalanchego/graft/evm/sync/code"
	"github.com/ava-labs/avalanchego/graft/evm/sync/handlers"
	"github.com/ava-labs/avalanchego/graft/evm/sync/synctest"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/p2p"
	"github.com/ava-labs/avalanchego/network/p2p/peertracker"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"
	"github.com/ava-labs/avalanchego/vms/evm/statesync/statesynctest"

	handlerstats "github.com/ava-labs/avalanchego/graft/evm/sync/handlers/stats"
	leafproto "github.com/ava-labs/avalanchego/vms/evm/statesync/hashdb"
	evmtypes "github.com/ava-labs/avalanchego/vms/evm/types"
)

const testRequestSize = 1024

var errInterrupted = errors.New("interrupted sync")

type syncTest struct {
	ctx               context.Context
	prepareForTest    func(t *testing.T, r *rand.Rand) (clientDB state.Database, serverDB state.Database, syncRoot common.Hash)
	afterSetup        func()
	expectedError     error
	GetLeafsIntercept func(message.LeafsRequest, message.LeafsResponse) (message.LeafsResponse, error)
	GetCodeIntercept  func([]common.Hash, [][]byte) ([][]byte, error)
}

func testSync(t *testing.T, test syncTest, c codec.Manager, leafReqType message.LeafsRequestType) {
	t.Helper()
	ctx := t.Context()
	if test.ctx != nil {
		ctx = test.ctx
	}
	r := rand.New(rand.NewSource(1))
	clientDB, serverDB, root := test.prepareForTest(t, r)
	clientEthDB, ok := clientDB.DiskDB().(ethdb.Database)
	require.Truef(t, ok, "%T is not an ethdb.Database", clientDB.DiskDB())

	leafsRequestHandler := handlers.NewLeafsRequestHandler(serverDB.TrieDB(), message.StateTrieKeyLength, nil, c, handlerstats.NewNoopHandlerStats())
	codeRequestHandler := handlers.NewCodeRequestHandler(serverDB.DiskDB(), c, handlerstats.NewNoopHandlerStats())
	mockClient := client.NewTestClient(c, leafsRequestHandler, codeRequestHandler, nil)
	// Set intercept functions for the mock client
	mockClient.GetLeafsIntercept = test.GetLeafsIntercept
	mockClient.GetCodeIntercept = test.GetCodeIntercept

	// Create the code fetcher.
	fetcher, err := code.NewQueue(clientEthDB)
	require.NoError(t, err, "failed to create code fetcher")

	// Create the consumer code syncer.
	codeSyncer, err := code.NewSyncer(mockClient, clientEthDB, fetcher.CodeHashes())
	require.NoError(t, err, "failed to create code syncer")

	// Create the state syncer.
	stateSyncer, err := NewSyncer(
		loggingtest.New(t, logging.Debug),
		client.NewLeafFetcher(mockClient, leafReqType, message.StateTrieNode),
		clientEthDB,
		root,
		fetcher,
		testRequestSize,
		WithBatchSize(1000), // Use a lower batch size in order to get test coverage of batches being written early.
	)
	require.NoError(t, err, "failed to create state syncer")

	if test.afterSetup != nil {
		test.afterSetup()
	}

	// Run both syncers concurrently and wait for the first error.
	eg, egCtx := errgroup.WithContext(ctx)
	eg.Go(func() error { return codeSyncer.Sync(egCtx) })
	eg.Go(func() error { return stateSyncer.Sync(egCtx) })

	err = eg.Wait()
	require.ErrorIs(t, err, test.expectedError, "unexpected error during sync")

	if test.expectedError != nil {
		return
	}

	assertDBConsistency(t, root, clientDB, serverDB)
}

// testSyncResumes tests a series of syncTests work as expected, invoking a callback function after each
// successive step.
func testSyncResumes(t *testing.T, steps []syncTest, stepCallback func(), c codec.Manager, leafReqType message.LeafsRequestType) {
	for _, test := range steps {
		testSync(t, test, c, leafReqType)
		stepCallback()
	}
}

func TestSimpleSyncCases(t *testing.T) {
	var (
		numAccounts      = 250
		numAccountsSmall = 10
		clientErr        = errors.New("dummy client error")
	)
	tests := map[string]syncTest{
		"accounts": {
			prepareForTest: func(t *testing.T, r *rand.Rand) (state.Database, state.Database, common.Hash) {
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, numAccounts, nil)
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
		},
		"accounts with code": {
			prepareForTest: func(t *testing.T, r *rand.Rand) (state.Database, state.Database, common.Hash) {
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, numAccounts, func(t *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
					if index%3 == 0 {
						codeBytes := make([]byte, 256)
						_, err := r.Read(codeBytes)
						require.NoError(t, err, "error reading random code bytes")

						codeHash := crypto.Keccak256Hash(codeBytes)
						rawdb.WriteCode(serverDB.DiskDB(), codeHash, codeBytes)
						account.CodeHash = codeHash[:]
					}
					return account
				})
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
		},
		"accounts with code and storage": {
			prepareForTest: func(t *testing.T, r *rand.Rand) (state.Database, state.Database, common.Hash) {
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccountsWithStorageAndCode(t, r, serverDB, types.EmptyRootHash, numAccounts)
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
		},
		"accounts with storage": {
			prepareForTest: func(t *testing.T, r *rand.Rand) (state.Database, state.Database, common.Hash) {
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, numAccounts, func(t *testing.T, i int, addr common.Address, account types.StateAccount, storageTr state.Trie) types.StateAccount {
					if i%5 == 0 {
						synctest.FillStorageForAccount(t, r, 16, addr, storageTr)
					}
					return account
				})
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
		},
		"accounts with overlapping storage": {
			prepareForTest: func(t *testing.T, r *rand.Rand) (state.Database, state.Database, common.Hash) {
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccountsWithOverlappingStorage(t, r, serverDB, common.Hash{}, numAccounts, 3)
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
		},
		"failed to fetch leafs": {
			prepareForTest: func(t *testing.T, r *rand.Rand) (state.Database, state.Database, common.Hash) {
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, numAccountsSmall, nil)
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
			GetLeafsIntercept: func(_ message.LeafsRequest, _ message.LeafsResponse) (message.LeafsResponse, error) {
				return message.LeafsResponse{}, clientErr
			},
			expectedError: clientErr,
		},
		"failed to fetch code": {
			prepareForTest: func(t *testing.T, r *rand.Rand) (state.Database, state.Database, common.Hash) {
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccountsWithStorageAndCode(t, r, serverDB, types.EmptyRootHash, numAccountsSmall)
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
			GetCodeIntercept: func(_ []common.Hash, _ [][]byte) ([][]byte, error) {
				return nil, clientErr
			},
			expectedError: clientErr,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
				testSync(t, test, c, leafReqType)
			})
		})
	}
}

func TestCancelSync(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		r := rand.New(rand.NewSource(1))
		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		testSync(t, syncTest{
			ctx: ctx,
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				// Create trie with 2000 accounts (more than one leaf request)
				serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
				root, _ := synctest.FillAccountsWithStorageAndCode(t, r, serverDB, types.EmptyRootHash, 2000)
				return state.NewDatabase(rawdb.NewMemoryDatabase()), serverDB, root
			},
			expectedError: context.Canceled,
			GetLeafsIntercept: func(_ message.LeafsRequest, lr message.LeafsResponse) (message.LeafsResponse, error) {
				cancel()
				return lr, nil
			},
		}, c, leafReqType)
	})
}

// interruptLeafsIntercept provides the parameters to the getLeafsIntercept
// function which returns [errInterrupted] after passing through [numRequests]
// leafs requests for [root].
type interruptLeafsIntercept struct {
	numRequests    atomic.Uint32
	interruptAfter uint32
	root           common.Hash
}

// getLeafsIntercept can be passed to testClient and returns an unmodified
// response for the first [numRequest] requests for leafs from [root].
// After that, all requests for leafs from [root] return [errInterrupted].
func (i *interruptLeafsIntercept) getLeafsIntercept(request message.LeafsRequest, response message.LeafsResponse) (message.LeafsResponse, error) {
	if request.RootHash() == i.root {
		if numRequests := i.numRequests.Add(1); numRequests > i.interruptAfter {
			return message.LeafsResponse{}, errInterrupted
		}
	}
	return response, nil
}

func TestResumeSyncAccountsTrieInterrupted(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		r := rand.New(rand.NewSource(1))
		serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
		root, _ := synctest.FillAccountsWithOverlappingStorage(t, r, serverDB, common.Hash{}, 2000, 3)
		clientDB := state.NewDatabase(rawdb.NewMemoryDatabase())
		intercept := &interruptLeafsIntercept{
			root:           root,
			interruptAfter: 1,
		}
		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
			expectedError:     errInterrupted,
			GetLeafsIntercept: intercept.getLeafsIntercept,
		}, c, leafReqType)

		require.GreaterOrEqual(t, intercept.numRequests.Load(), uint32(2))

		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
		}, c, leafReqType)
	})
}

func TestResumeSyncLargeStorageTrieInterrupted(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		r := rand.New(rand.NewSource(1))
		serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())

		largeStorageRoot, _, _ := synctest.GenerateIndependentTrie(t, r, serverDB.TrieDB(), 2000, common.HashLength)
		root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, 2000, func(_ *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
			// Set the root for a single account
			if index == 10 {
				account.Root = largeStorageRoot
			}
			return account
		})
		clientDB := state.NewDatabase(rawdb.NewMemoryDatabase())
		intercept := &interruptLeafsIntercept{
			root:           largeStorageRoot,
			interruptAfter: 1,
		}
		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
			expectedError:     errInterrupted,
			GetLeafsIntercept: intercept.getLeafsIntercept,
		}, c, leafReqType)

		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
		}, c, leafReqType)
	})
}

func TestResumeSyncToNewRootAfterLargeStorageTrieInterrupted(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		r := rand.New(rand.NewSource(1))
		serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())

		largeStorageRoot1, _, _ := synctest.GenerateIndependentTrie(t, r, serverDB.TrieDB(), 2000, common.HashLength)
		largeStorageRoot2, _, _ := synctest.GenerateIndependentTrie(t, r, serverDB.TrieDB(), 2000, common.HashLength)
		root1, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, 2000, func(_ *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
			// Set the root for a single account
			if index == 10 {
				account.Root = largeStorageRoot1
			}
			return account
		})
		root2, _ := synctest.FillAccounts(t, r, serverDB, root1, 100, func(_ *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
			if index == 20 {
				account.Root = largeStorageRoot2
			}
			return account
		})
		clientDB := state.NewDatabase(rawdb.NewMemoryDatabase())
		intercept := &interruptLeafsIntercept{
			root:           largeStorageRoot1,
			interruptAfter: 1,
		}
		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root1
			},
			expectedError:     errInterrupted,
			GetLeafsIntercept: intercept.getLeafsIntercept,
		}, c, leafReqType)

		<-snapshot.WipeSnapshot(clientDB.DiskDB(), false)

		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root2
			},
		}, c, leafReqType)
	})
}

func TestResumeSyncLargeStorageTrieWithConsecutiveDuplicatesInterrupted(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		r := rand.New(rand.NewSource(1))
		serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())

		largeStorageRoot, _, _ := synctest.GenerateIndependentTrie(t, r, serverDB.TrieDB(), 2000, common.HashLength)
		root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, 100, func(_ *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
			// Set the root for 2 successive accounts
			if index == 10 || index == 11 {
				account.Root = largeStorageRoot
			}
			return account
		})
		clientDB := state.NewDatabase(rawdb.NewMemoryDatabase())
		intercept := &interruptLeafsIntercept{
			root:           largeStorageRoot,
			interruptAfter: 1,
		}
		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
			expectedError:     errInterrupted,
			GetLeafsIntercept: intercept.getLeafsIntercept,
		}, c, leafReqType)

		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
		}, c, leafReqType)
	})
}

func TestResumeSyncLargeStorageTrieWithSpreadOutDuplicatesInterrupted(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		r := rand.New(rand.NewSource(1))
		serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())

		largeStorageRoot, _, _ := synctest.GenerateIndependentTrie(t, r, serverDB.TrieDB(), 2000, common.HashLength)
		root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, 100, func(_ *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
			if index == 10 || index == 90 {
				account.Root = largeStorageRoot
			}
			return account
		})
		clientDB := state.NewDatabase(rawdb.NewMemoryDatabase())
		intercept := &interruptLeafsIntercept{
			root:           largeStorageRoot,
			interruptAfter: 1,
		}
		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
			expectedError:     errInterrupted,
			GetLeafsIntercept: intercept.getLeafsIntercept,
		}, c, leafReqType)

		testSync(t, syncTest{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			},
		}, c, leafReqType)
	})
}

func TestResyncNewRootAfterDeletes(t *testing.T) {
	for name, test := range map[string]struct {
		deleteBetweenSyncs func(*testing.T, common.Hash, state.Database)
	}{
		"delete code": {
			deleteBetweenSyncs: func(t *testing.T, _ common.Hash, clientDB state.Database) {
				// delete code
				it := clientDB.DiskDB().NewIterator(rawdb.CodePrefix, nil)
				defer it.Release()
				for it.Next() {
					if len(it.Key()) != len(rawdb.CodePrefix)+common.HashLength {
						continue
					}
					require.NoError(t, clientDB.DiskDB().Delete(it.Key()), "failed to delete code hash %x", it.Key()[len(rawdb.CodePrefix):])
				}
				require.NoError(t, it.Error(), "error iterating over code hashes")

				// delete code-to-fetch markers to avoid syncer trying to fetch old code
				codeToFetchIt := customrawdb.NewCodeToFetchIterator(clientDB.DiskDB())
				defer codeToFetchIt.Release()
				for codeToFetchIt.Next() {
					codeHash := common.BytesToHash(codeToFetchIt.Key()[len(customrawdb.CodeToFetchPrefix):])
					require.NoError(t, customrawdb.DeleteCodeToFetch(clientDB.DiskDB(), codeHash), "failed to delete code-to-fetch marker for hash %x", codeHash)
				}
				require.NoError(t, codeToFetchIt.Error(), "error iterating over code-to-fetch markers")
			},
		},
		"delete intermediate storage nodes": {
			deleteBetweenSyncs: func(t *testing.T, root common.Hash, clientDB state.Database) {
				clientTrieDB := clientDB.TrieDB()
				tr, err := trie.New(trie.TrieID(root), clientTrieDB)
				require.NoError(t, err, "failed to create trie for root %s", root)
				nodeIt, err := tr.NodeIterator(nil)
				require.NoError(t, err, "failed to create node iterator for root %s", root)
				it := trie.NewIterator(nodeIt)
				accountsWithStorage := 0

				// keep track of storage tries we delete trie nodes from
				// so we don't try to do it again if another account has
				// the same storage root.
				corruptedStorageRoots := make(map[common.Hash]struct{})
				for it.Next() {
					var acc types.StateAccount
					require.NoError(t, rlp.DecodeBytes(it.Value, &acc), "failed to decode account at key %x", it.Key)
					if acc.Root == types.EmptyRootHash {
						continue
					}
					if _, found := corruptedStorageRoots[acc.Root]; found {
						// avoid trying to delete nodes from a trie we have already deleted nodes from
						continue
					}
					accountsWithStorage++
					if accountsWithStorage%2 != 0 {
						continue
					}
					corruptedStorageRoots[acc.Root] = struct{}{}
					tr, err := trie.New(trie.TrieID(acc.Root), clientTrieDB)
					require.NoError(t, err, "failed to create trie for root %s", acc.Root)
					synctest.CorruptTrie(t, clientDB.DiskDB(), tr, 2)
				}
				require.NoError(t, it.Err, "error iterating over trie nodes")
			},
		},
		"delete intermediate account trie nodes": {
			deleteBetweenSyncs: func(t *testing.T, root common.Hash, clientDB state.Database) {
				clientTrieDB := clientDB.TrieDB()
				tr, err := trie.New(trie.TrieID(root), clientTrieDB)
				require.NoError(t, err, "failed to create trie for root %s", root)
				synctest.CorruptTrie(t, clientDB.DiskDB(), tr, 5)
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
				testSyncerSyncsToNewRoot(t, test.deleteBetweenSyncs, c, leafReqType)
			})
		})
	}
}

func testSyncerSyncsToNewRoot(t *testing.T, deleteBetweenSyncs func(*testing.T, common.Hash, state.Database), c codec.Manager, leafReqType message.LeafsRequestType) {
	r := rand.New(rand.NewSource(1))
	clientDB := state.NewDatabase(rawdb.NewMemoryDatabase())
	serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())

	root1, _ := synctest.FillAccountsWithOverlappingStorage(t, r, serverDB, common.Hash{}, 1000, 3)
	root2, _ := synctest.FillAccountsWithOverlappingStorage(t, r, serverDB, root1, 1000, 3)

	called := false

	testSyncResumes(t, []syncTest{
		{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root1
			},
		},
		{
			prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root2
			},
		},
	}, func() {
		// Only perform the delete stage once
		if called {
			return
		}
		called = true
		// delete snapshot first since this is not the responsibility of the EVM State Syncer
		<-snapshot.WipeSnapshot(clientDB.DiskDB(), false)

		deleteBetweenSyncs(t, root1, clientDB)
	}, c, leafReqType)
}

// assertDBConsistency checks [serverTrieDB] and [clientTrieDB] have the same EVM state trie at [root],
// and that [clientTrieDB.DiskDB] has corresponding account & snapshot values.
// Also verifies any code referenced by the EVM state is present in [clientTrieDB] and the hash is correct.
func assertDBConsistency(t testing.TB, root common.Hash, clientDB, serverDB state.Database) {
	numSnapshotAccounts := 0
	accountIt := customrawdb.NewAccountSnapshotsIterator(clientDB.DiskDB())
	defer accountIt.Release()
	for accountIt.Next() {
		if !bytes.HasPrefix(accountIt.Key(), rawdb.SnapshotAccountPrefix) || len(accountIt.Key()) != len(rawdb.SnapshotAccountPrefix)+common.HashLength {
			continue
		}
		numSnapshotAccounts++
	}
	require.NoError(t, accountIt.Error(), "error iterating over account snapshots")
	trieAccountLeaves := 0

	synctest.AssertTrieConsistency(t, root, serverDB.TrieDB(), clientDB.TrieDB(), func(key, val []byte) error {
		trieAccountLeaves++
		accHash := common.BytesToHash(key)
		var acc types.StateAccount
		if err := rlp.DecodeBytes(val, &acc); err != nil {
			return err
		}
		// check snapshot consistency
		snapshotVal := rawdb.ReadAccountSnapshot(clientDB.DiskDB(), accHash)
		expectedSnapshotVal := types.SlimAccountRLP(acc)
		require.Equal(t, expectedSnapshotVal, snapshotVal)

		// check code consistency
		if !bytes.Equal(acc.CodeHash, types.EmptyCodeHash[:]) {
			codeHash := common.BytesToHash(acc.CodeHash)
			code := rawdb.ReadCode(clientDB.DiskDB(), codeHash)
			actualHash := crypto.Keccak256Hash(code)
			require.NotEmpty(t, code)
			require.Equal(t, codeHash, actualHash)
		}
		if acc.Root == types.EmptyRootHash {
			return nil
		}

		storageIt := rawdb.IterateStorageSnapshots(clientDB.DiskDB(), accHash)
		defer storageIt.Release()

		snapshotStorageKeysCount := 0
		for storageIt.Next() {
			snapshotStorageKeysCount++
		}

		storageTrieLeavesCount := 0

		// check storage trie and storage snapshot consistency
		synctest.AssertTrieConsistency(t, acc.Root, serverDB.TrieDB(), clientDB.TrieDB(), func(key, val []byte) error {
			storageTrieLeavesCount++
			snapshotVal := rawdb.ReadStorageSnapshot(clientDB.DiskDB(), accHash, common.BytesToHash(key))
			require.Equal(t, val, snapshotVal)
			return nil
		})

		require.Equal(t, storageTrieLeavesCount, snapshotStorageKeysCount)
		return nil
	})

	// Check that the number of accounts in the snapshot matches the number of leaves in the accounts trie
	require.Equal(t, trieAccountLeaves, numSnapshotAccounts)
}

// The syncer reconstructs the same state over the proto leaf protocol as it does
// over the message protocol, which is what makes the driver transport neutral.
func TestSyncOverProtoLeafProtocol(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	r := rand.New(rand.NewSource(1))
	serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
	root, _ := synctest.FillAccountsWithOverlappingStorage(t, r, serverDB, common.Hash{}, 250, 3)

	clientDB := state.NewDatabase(rawdb.NewMemoryDatabase())
	clientEthDB, ok := clientDB.DiskDB().(ethdb.Database)
	require.Truef(t, ok, "%T is not an ethdb.Database", clientDB.DiskDB())

	log := loggingtest.New(t, logging.Debug)
	net, tracker := statesynctest.NewSelfNetwork(t, ctx, ids.GenerateTestNodeID())
	require.NoError(t, leafproto.RegisterHandler(log, net, p2p.EVMLeafRequestHandlerID, serverDB.TrieDB(), common.HashLength))

	codeQueue, err := code.NewQueue(clientEthDB)
	require.NoError(t, err)

	stateSyncer, err := NewSyncer(
		log,
		leafproto.NewClient(
			log,
			peertracker.NewClient(net, p2p.EVMLeafRequestHandlerID, tracker),
			common.HashLength,
		),
		clientEthDB,
		root,
		codeQueue,
		testRequestSize,
		WithBatchSize(1000),
	)
	require.NoError(t, err)
	require.NoError(t, stateSyncer.Sync(ctx))

	assertDBConsistency(t, root, clientDB, serverDB)
}

// TestResumeSyncSharedStorageTrie ensures that if any database writes fail,
// the syncer can recover gracefully on restart.
func TestResumeSyncSharedStorageTrie(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		r := rand.New(rand.NewSource(1))
		serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())

		sharedRoot, _, _ := synctest.GenerateIndependentTrie(t, r, serverDB.TrieDB(), 500, common.HashLength)
		root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, 20, func(_ *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
			if index >= 5 && index < 10 {
				account.Root = sharedRoot
			}
			return account
		})
		prepare := func(clientDB state.Database) func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
			return func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
				return clientDB, serverDB, root
			}
		}

		// The required number of writes for success is deterministic.
		fdb := saetest.NewFlakyDB(memdb.New(), math.MaxInt)
		testSync(t, syncTest{
			prepareForTest: prepare(state.NewDatabase(evmtypes.NewEthDB(fdb))),
			afterSetup:     func() { fdb.SetFailAfter(math.MaxInt) }, // Resets the call count.
		}, c, leafReqType)
		numWrites := fdb.Calls()

		// The exact db write where some values for a storage root are written is unknown.
		for failAfter := range numWrites {
			t.Run(fmt.Sprintf("fail_after_%d", failAfter), func(t *testing.T) {
				t.Parallel()

				fdb := saetest.NewFlakyDB(memdb.New(), math.MaxInt)
				clientDB := state.NewDatabase(evmtypes.NewEthDB(fdb))
				testSync(t, syncTest{
					prepareForTest: prepare(clientDB),
					afterSetup:     func() { fdb.SetFailAfter(failAfter) }, // Setup writes are exempt.
					expectedError:  saetest.ErrInjected,
				}, c, leafReqType)

				fdb.SetFailAfter(math.MaxInt)
				testSync(t, syncTest{prepareForTest: prepare(clientDB)}, c, leafReqType)
			})
		}
	})
}

// maxBatchDB records the size of the largest batch written to it.
type maxBatchDB struct {
	ethdb.Database

	lock sync.Mutex
	max  int
}

func (m *maxBatchDB) NewBatch() ethdb.Batch {
	return &maxBatch{Batch: m.Database.NewBatch(), db: m}
}

type maxBatch struct {
	ethdb.Batch
	db *maxBatchDB
}

func (b *maxBatch) Write() error {
	b.db.lock.Lock()
	b.db.max = max(b.db.max, b.ValueSize())
	b.db.lock.Unlock()
	return b.Batch.Write()
}

// TestSharedStorageTrieBatchSize ensures that the largest batch written during
// a sync does not grow with the number of accounts sharing a storage root.
func TestSharedStorageTrieBatchSize(t *testing.T) {
	t.Parallel()
	messagetest.ForEachCodec(t, func(c codec.Manager, leafReqType message.LeafsRequestType) {
		largestBatch := func(numSharing int) int {
			r := rand.New(rand.NewSource(1))
			serverDB := state.NewDatabase(rawdb.NewMemoryDatabase())
			sharedRoot, _, _ := synctest.GenerateIndependentTrie(t, r, serverDB.TrieDB(), 500, common.HashLength)
			root, _ := synctest.FillAccounts(t, r, serverDB, common.Hash{}, 20, func(_ *testing.T, index int, _ common.Address, account types.StateAccount, _ state.Trie) types.StateAccount {
				if index < numSharing {
					account.Root = sharedRoot
				}
				return account
			})

			db := &maxBatchDB{Database: rawdb.NewMemoryDatabase()}
			testSync(t, syncTest{
				prepareForTest: func(*testing.T, *rand.Rand) (state.Database, state.Database, common.Hash) {
					return state.NewDatabase(db), serverDB, root
				},
			}, c, leafReqType)
			return db.max
		}

		require.Equal(t, largestBatch(1), largestBatch(10), "largest batch with 1 vs 10 accounts sharing a storage root")
	})
}
