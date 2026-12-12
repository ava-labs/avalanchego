// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arr4n/shed/testerr"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/rawdb"
	"github.com/ava-labs/libevm/core/state"
	"github.com/ava-labs/libevm/core/txpool"
	"github.com/ava-labs/libevm/core/txpool/legacypool"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/crypto"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/libevm"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/ava-labs/libevm/log"
	"github.com/ava-labs/libevm/params"
	"github.com/ava-labs/libevm/rlp"
	"github.com/ava-labs/libevm/rpc"
	"github.com/ava-labs/libevm/trie"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/snow/snowtest"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/utils/units"
	"github.com/ava-labs/avalanchego/version"
	"github.com/ava-labs/avalanchego/vms/evm/adaptor"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/blocks/blockstest"
	"github.com/ava-labs/avalanchego/vms/evm/cmputils"
	"github.com/ava-labs/avalanchego/vms/evm/evmclient"
	"github.com/ava-labs/avalanchego/vms/evm/firewood"
	"github.com/ava-labs/avalanchego/vms/evm/gastime"
	"github.com/ava-labs/avalanchego/vms/evm/hook"
	"github.com/ava-labs/avalanchego/vms/evm/hook/hookstest"
	"github.com/ava-labs/avalanchego/vms/evm/saedb"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"
	"github.com/ava-labs/avalanchego/vms/evm/saetest/escrow"
	"github.com/ava-labs/avalanchego/vms/evm/txgossip/txgossiptest"

	snowcommon "github.com/ava-labs/avalanchego/snow/engine/common"
	saeparams "github.com/ava-labs/avalanchego/vms/evm/params"
	saerpc "github.com/ava-labs/avalanchego/vms/evm/sae/rpc"
	saetypes "github.com/ava-labs/avalanchego/vms/evm/types"
	libevmhookstest "github.com/ava-labs/libevm/libevm/hookstest"
)

func TestMain(m *testing.M) {
	log.SetDefault(log.NewLogger(log.NewTerminalHandlerWithLevel(os.Stderr, log.LevelError, true)))

	goleak.VerifyTestMain(m, saetest.GoleakOptions()...)
}

var _ saetest.Peer = (*SUT)(nil)

// SUT is the system under test. Testing SHOULD be performed via the embedded
// types as these most accurately reflect the public API. Any access to the
// other fields SHOULD instead be exposed as methods, such as [SUT.stateAt], to
// avoid over-reliance on internal implementation details.
type SUT struct {
	block.ChainVM
	*evmclient.Client

	wallet *saetest.Wallet
	db     ethdb.Database
	hooks  *hookstest.Stub
	logger logging.Logger
	sender *saetest.Sender

	rawVM   *VM
	genesis *blocks.Block
	close   func()
}

func (s *SUT) NodeID() ids.NodeID      { return s.rawVM.snowCtx.NodeID }
func (s *SUT) Sender() *saetest.Sender { return s.sender }

type (
	sutConfig struct {
		hooks           *hookstest.Stub
		vmConfig        Config
		logger          logging.Logger
		logLevel        logging.Level // ignored if logger is non-nil
		genesis         core.Genesis
		db              database.Database
		precompiles     map[common.Address]libevm.PrecompiledContract
		nodeID          ids.NodeID
		validators      set.Set[ids.NodeID]
		dataDir         string
		wantShutdownErr testerr.Want
	}
	sutOption = options.Option[sutConfig]
)

// withNodeID overrides the SUT's randomly generated NodeID.
func withNodeID(id ids.NodeID) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.nodeID = id
	})
}

// withValidators adds each NodeID to the validator set with weight 1.
func withValidators(vdrs set.Set[ids.NodeID]) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.validators = vdrs
	})
}

// chainID is made a global to keep it constant across multiple SUTs.
var chainID = ids.GenerateTestID()

// tryNewSUT constructs a [SUT], returning any initialization error. Tests
// SHOULD use [newSUT] unless asserting on such errors.
func tryNewSUT(tb testing.TB, numAccounts uint, opts ...sutOption) (*SUT, error) {
	tb.Helper()

	// gasTarget is approximately the current C-Chain mainnet gas target as of
	// 7/23/26. A much larger target would force transactions to specify more
	// gas per byte; see txgossip.minGasForSize.
	const gasTarget = 4_000_000

	mempoolConf := legacypool.DefaultConfig // copies
	mempoolConf.Journal = "/dev/null"

	keys := saetest.NewUNSAFEKeyChain(tb, numAccounts)

	xdb := saetest.NewExecutionResultsDB()
	conf := options.ApplyTo(&sutConfig{
		hooks: hookstest.NewStub(gasTarget, hookstest.WithExecutionResultsDBFn(func(string) (saetypes.ExecutionResults, error) {
			return xdb, nil
		})),
		vmConfig: Config{
			MempoolConfig: mempoolConf,
			DBConfig: saedb.Config{
				CommitInterval: saedb.DefaultCommitInterval,
			},
			RPCConfig: saerpc.Config{APIs: saerpc.DefaultAPIs()},
		},
		logLevel: logging.Debug,
		genesis: core.Genesis{
			Config:     saetest.ChainConfig(),
			Alloc:      saetest.MaxAllocFor(keys.Addresses()...),
			Timestamp:  saeparams.TauSeconds,
			BaseFee:    big.NewInt(1),
			Difficulty: big.NewInt(0), // irrelevant but required
		},
		db:      memdb.New(),
		dataDir: tb.TempDir(),
		nodeID:  ids.GenerateTestNodeID(),
	}, opts...)

	vm := NewSinceGenesis(hookstest.Conformance(tb, conf.hooks), conf.vmConfig)
	snow := adaptor.Convert(vm)

	ctx := tb.Context()
	switch l := conf.logger.(type) {
	case nil:
		ll := loggingtest.New(tb, conf.logLevel)
		conf.logger = ll
		ctx = ll.CancelOnError(ctx)

	case *loggingtest.Logger:
		ctx = l.CancelOnError(ctx)
	}

	snowCtx := snowtest.Context(tb, chainID)
	snowCtx.Log = conf.logger
	snowCtx.ChainDataDir = conf.dataDir
	snowCtx.NodeID = conf.nodeID
	saetest.SetValidators(tb, snowCtx.ValidatorState, conf.validators)

	sender := saetest.NewSender(tb, conf.validators)

	if err := snow.Initialize(
		ctx,
		snowCtx,
		conf.db,
		marshalJSON(tb, conf.genesis),
		nil, // upgrade bytes
		nil, // config bytes (not ChainConfig)
		nil, // Fxs
		sender,
	); err != nil {
		return nil, err
	}

	if len(conf.precompiles) > 0 {
		// All precompile registrations must occur after the VM is initialized,
		// since [libevmhookstest.Stub] doesn't support JSON round-tripping,
		// However, it must occur before the cleanup ensuring that all blocks
		// are executed, since registering the precompile also adds a cleanup to
		// remove the libevm registration.
		registerPrecompiles(tb, conf.precompiles)
	}
	closeOnce := sync.OnceFunc(func() {
		ctx := context.WithoutCancel(tb.Context())
		require.NoError(tb, vm.last.accepted.Load().WaitUntilExecuted(ctx), "{last-accepted block}.WaitUntilExecuted()")
		if diff := testerr.Diff(snow.Shutdown(ctx), conf.wantShutdownErr); diff != "" {
			tb.Errorf("%T.Shutdown() %s", snow, diff)
		}
	})
	tb.Cleanup(closeOnce)

	// Avalanchego marks the local node as connected so that p2p protocols
	// don't need to treat our node as a special case.
	require.NoErrorf(tb, snow.Connected(ctx, snowCtx.NodeID, version.Current), "Connected(%s)", snowCtx.NodeID)

	rpcClient := dialRPC(ctx, tb, snow, "ws", wsHTTPExtensionPath)
	sut := &SUT{
		ChainVM: snow,
		Client:  evmclient.New(rpcClient),

		wallet: saetest.NewWalletWithKeyChain(
			keys,
			types.LatestSigner(conf.genesis.Config),
		),
		db:     saetypes.NewEthDB(conf.db),
		hooks:  conf.hooks,
		logger: conf.logger,
		sender: sender,

		rawVM:   vm.VM,
		genesis: vm.last.settled.Load(),
		close:   closeOnce,
	}
	sender.Start(tb, sut)
	return sut, nil
}

func newSUT(tb testing.TB, numAccounts uint, opts ...sutOption) (context.Context, *SUT) {
	tb.Helper()

	sut, err := tryNewSUT(tb, numAccounts, opts...)
	require.NoError(tb, err, "Initialize()")
	return sut.context(tb), sut
}

// dialRPC serves the handler that snow creates for the HTTP extension `path`
// and returns a client connected to it via `scheme`, typically "ws" for
// [wsHTTPExtensionPath] or "http" for [rpcHTTPExtensionPath].
func dialRPC(ctx context.Context, tb testing.TB, snow block.ChainVM, scheme, path string) *rpc.Client {
	tb.Helper()

	handlers, err := snow.CreateHandlers(ctx)
	require.NoErrorf(tb, err, "%T.CreateHandlers()", snow)

	// [http.StateHijacked] immediately removes the connection from the
	// [httptest.Server]'s internal waitgroup, so it doesn't wait on
	// [httptest.Server.Close] for the websocket connection to close. However,
	// the [http.Handler] still doesn't return until the websocket is closed AND
	// all inflight calls have completed. See additional documentation of this
	// behavior at [http.Server.RegisterOnShutdown].
	var inflight sync.WaitGroup
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inflight.Add(1)
		defer inflight.Done()
		handlers[path].ServeHTTP(w, r)
	})
	tb.Cleanup(inflight.Wait)
	server := httptest.NewServer(h)
	tb.Cleanup(server.Close)

	url := scheme + "://" + server.Listener.Addr().String()
	client, err := rpc.DialContext(ctx, url)
	require.NoErrorf(tb, err, "rpc.DialContext(ctx, %q)", url)
	tb.Cleanup(client.Close)
	return client
}

func marshalJSON(tb testing.TB, v any) []byte {
	tb.Helper()
	buf, err := json.Marshal(v)
	require.NoErrorf(tb, err, "json.Marshal(%T)", v)
	return buf
}

// withVMTime returns an option to configure a new SUT's "now" function along
// with a [saetest.Clock] to access and advance the time at nanosecond
// resolution.
func withVMTime(tb testing.TB, startTime time.Time) (sutOption, *saetest.Clock) {
	tb.Helper()
	c := saetest.NewClock(startTime, time.Nanosecond)
	opt := options.Func[sutConfig](func(cfg *sutConfig) {
		cfg.hooks.Now = c.Now
		cfg.vmConfig.Now = c.Now
	})

	return opt, c
}

// withExecResultsDB returns an option that replaces the default
// execution-results database with the provided one.
func withExecResultsDB(hdb database.HeightIndex) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.hooks.ExecutionResultsDBFn = func(string) (saetypes.ExecutionResults, error) {
			return saetypes.ExecutionResults{HeightIndex: hdb}, nil
		}
	})
}

func withCommitInterval(interval uint64) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.DBConfig.CommitInterval = interval
	})
}

func withDB(db database.Database) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.db = db
	})
}

// withFirewood selects Firewood as the trie database instead of the default
// HashDB.
func withFirewood() sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.DBConfig.Scheme = firewood.Scheme
	})
}

// withArchival disables pruning, persisting every executed state root.
func withArchival() sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.DBConfig.Archival = true
	})
}

// withSnapshot enables the state snapshot with a minimal cache.
func withSnapshot() sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.DBConfig.SnapshotCacheMiB = 1
	})
}

// withAdmitTransaction sets the admission hook before the VM starts, since the
// mempool calls it from gossip goroutines.
func withAdmitTransaction(
	fn func(common.Address, *types.Transaction, hook.SettledView) error,
) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.hooks.AdmitTransactionFn = fn
	})
}

func withBloomSectionSize(size uint64) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.RPCConfig.BlocksPerBloomSection = size
	})
}

// withBlockingPrecompile adds a precompile that will block
// all execution until the releasing function returned is called.
// This should be called prior to closing the VM to prevent goroutine
// leaks. The releaser can be called multiple times.
func withBlockingPrecompile(addr common.Address) (sutOption, func()) {
	unblock := make(chan struct{})
	p := vm.NewStatefulPrecompile(func(vm.PrecompileEnvironment, []byte) ([]byte, error) {
		<-unblock
		return nil, nil
	})
	return withPrecompile(addr, p), sync.OnceFunc(func() { close(unblock) })
}

// withPrecompile adds any precompile at the specified address.
func withPrecompile(addr common.Address, precompile libevm.PrecompiledContract) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		if c.precompiles == nil {
			c.precompiles = make(map[common.Address]libevm.PrecompiledContract)
		}
		c.precompiles[addr] = precompile
	})
}

// registerPrecompiles registers all `precompiles` as a libevm precompile.
// As a side effect, a [testing.TB.Cleanup] will also be added, removing
// the registration. This cleanup must run AFTER all transactions are
// executed.
func registerPrecompiles(tb testing.TB, precompiles map[common.Address]libevm.PrecompiledContract) {
	tb.Helper()
	h := &libevmhookstest.Stub{
		PrecompileOverrides: precompiles,
	}
	h.Register(tb)
}

// context returns a [context.Context], derived from the [testing.TB]. If the
// SUT's default logger is a [loggingtest.Logger], the returned context is
// cancelled if said logger receives a log at [logging.Error] or higher.
//
//nolint:thelper // Not a helper
func (s *SUT) context(tb testing.TB) context.Context {
	if l, ok := s.logger.(*loggingtest.Logger); ok {
		return l.CancelOnError(tb.Context())
	}
	return tb.Context()
}

// mustSendTx guarantees all transactions are delivered to the mempool, which triggers
// an asynchronous reorg to move all possible transactions from the source addresses
// to the pending label.
func (s *SUT) mustSendTx(tb testing.TB, txs ...*types.Transaction) {
	tb.Helper()

	ctx := s.context(tb)
	for _, tx := range txs {
		require.NoErrorf(tb, s.Client.SendTransaction(ctx, tx), "%T.SendTransaction([%#x])", s.Client, tx.Hash())
	}
}

// sendTxsAndWaitUntilPending sends all `txs` to the mempool, and waits for
// each to be marked as pending.
//
// WARNING: if there is a block executing concurrently with this method,
// the pending state of the transactions may not be accurately reflected,
// resulting in a timeout.
func (s *SUT) sendTxsAndWaitUntilPending(tb testing.TB, txs ...*types.Transaction) {
	tb.Helper()

	s.mustSendTx(tb, txs...)
	s.waitUntilTxsPending(tb, txs...)
}

// waitUntilTxsPending waits until all `txs` are marked as pending in the mempool.
//
// WARNING: if there is a block executing concurrently with this method,
// the pending state of the transactions may not be accurately reflected,
// resulting in a timeout.
func (s *SUT) waitUntilTxsPending(tb testing.TB, txs ...*types.Transaction) {
	tb.Helper()

	txgossiptest.WaitUntilPending(tb, s.context(tb), s.rawVM.GethRPCBackends(), txs...)
}

// buildAndParseBlock adds all `txs` to the mempool and ensures they are pending,
// builds a new block and passes its bytes to [VM.ParseBlock], the result of
// which is returned. This is equivalent to a validator having received valid
// bytes from a peer, but with no element of consensus performed.
//
// A block at this stage is rarely useful and does not meet invariants required
// of a [blocks.Block], hence its return as a [snowman.Block].
func (s *SUT) buildAndParseBlock(tb testing.TB, preference *blocks.Block, txs ...*types.Transaction) snowman.Block {
	tb.Helper()
	s.sendTxsAndWaitUntilPending(tb, txs...)

	ctx := s.context(tb)
	require.NoError(tb, s.SetPreference(ctx, preference.ID()), "SetPreference()")

	proposed, err := s.BuildBlock(ctx)
	require.NoError(tb, err, "BuildBlock()")
	b, err := s.ParseBlock(ctx, proposed.Bytes())
	require.NoError(tb, err, "ParseBlock(BuildBlock().Bytes())")
	return b
}

func TestBuildBlockByteBackstop(t *testing.T) {
	const (
		numTxs       = 20
		calldataSize = 120 * units.KiB
	)
	ctx, sut := newSUT(t, numTxs)

	heavyTxs := make([]*types.Transaction, numTxs)
	for i := range heavyTxs {
		// Unique address to prevent legacypool race
		heavyTxs[i] = sut.wallet.SetNonceAndSign(t, i, &types.DynamicFeeTx{
			To:        &common.Address{},
			Gas:       params.TxGas + params.TxDataZeroGas*calldataSize,
			GasFeeCap: big.NewInt(1),
			Data:      make([]byte, calldataSize),
		})
	}

	txBytes := heavyTxs[0].Size()
	wantTxs := saeparams.TargetBlockBytes / txBytes
	require.Less(t, wantTxs, uint64(numTxs), "fixture must supply more transactions than fit in the byte budget")

	// Bypass mempool admission filtering so the builder backstop is exercised.
	errs := sut.rawVM.mempool.Pool.Add(heavyTxs, true /*local*/, false /*sync*/)
	require.NoError(t, errors.Join(errs...), "TxPool.Add()")
	txgossiptest.WaitUntilPending(t, ctx, sut.rawVM.GethRPCBackends(), heavyTxs...)

	built, err := sut.rawVM.blockBuilder.build(ctx, nil, sut.genesis)
	require.NoError(t, err, "blockBuilder.build()")

	builtTxs := built.Transactions()
	require.Equal(t, wantTxs, uint64(len(builtTxs)), "built block included unexpected transaction count")
	for i, tx := range builtTxs {
		require.Equalf(t, heavyTxs[i].Hash(), tx.Hash(), "built.Transactions()[%d].Hash()", i)
	}
}

func TestBuildBlockOpByteBackstop(t *testing.T) {
	newOp := func(mints int) hookstest.Op {
		return hookstest.Op{
			ID:        ids.GenerateTestID(),
			Gas:       1_000,
			GasFeeCap: *uint256.NewInt(params.Wei),
			Mint: slices.Repeat([]hookstest.AccountCredit{{
				Address: common.Address{1},
				Amount:  *uint256.NewInt(1),
			}}, mints),
		}
	}
	// Three big ops of which only two fit the byte budget, followed by a
	// small op that fits in the space left after the third is skipped.
	ops := []hookstest.Op{newOp(19_200), newOp(19_200), newOp(19_200), newOp(1)}

	var (
		big   = ops[0].Size()
		small = ops[3].Size()
	)
	require.LessOrEqual(t, 2*big+small, uint64(saeparams.TargetBlockBytes), "two big ops plus the small op must fit the byte budget")
	require.Greater(t, 3*big, uint64(saeparams.TargetBlockBytes), "three big ops must exceed the byte budget")

	ctx, sut := newSUT(t, 0, options.Func[sutConfig](func(c *sutConfig) {
		c.hooks.Ops = ops
	}))

	built, err := sut.rawVM.blockBuilder.build(ctx, nil, sut.genesis)
	require.NoError(t, err, "blockBuilder.build()")

	// The third op is too big and gets skipped, but one skip shouldn't stop
	// inclusion. The smaller op after it still fits, so it's included.
	want := []hook.Op{ops[0].AsOp(), ops[1].AsOp(), ops[3].AsOp()}
	got, err := sut.hooks.EndOfBlockOps(built.EthBlock())
	require.NoErrorf(t, err, "%T.EndOfBlockOps()", sut.hooks)
	require.Equal(t, want, got, "ops included in block")
}

func TestVerifyBlockSizeLimit(t *testing.T) {
	ctx, sut := newSUT(t, 1)
	lastAccepted := sut.lastAcceptedBlock(t)

	oversizedTx := sut.wallet.SetNonceAndSign(t, 0, &types.LegacyTx{
		Data: make([]byte, saeparams.MaxBlockBytes),
	})
	ethB := types.NewBlock(
		&types.Header{
			ParentHash: common.Hash(lastAccepted.ID()),
			Number:     new(big.Int).SetUint64(lastAccepted.Height() + 1),
		},
		types.Transactions{oversizedTx},
		nil, // uncles
		nil, // receipts
		saetest.TrieHasher(),
	)
	b := blockstest.NewBlock(t, ethB, nil, nil)
	require.ErrorIs(t, sut.rawVM.VerifyBlock(ctx, nil, b), errBlockTooLarge, "VerifyBlock()")
}

// createAndVerifyBlock calls [SUT.buildAndParseBlock] with the provided
// transactions. It verifies the block with [VM.VerifyBlock] (via the [adaptor])
// before returning it.
//
// Although the block is now in a functional state, it is still returned as a
// [snowman.Block] to expose its `Accept()` method, ensuring that we test via
// the public API as exposed to the consensus engine.
func (s *SUT) createAndVerifyBlock(tb testing.TB, preference *blocks.Block, txs ...*types.Transaction) snowman.Block {
	tb.Helper()
	b := s.buildAndParseBlock(tb, preference, txs...)
	require.NoErrorf(tb, b.Verify(s.context(tb)), "%T.Verify()", b)
	return b
}

// runConsensusLoopOnPreference is equivalent to [SUT.createAndVerifyBlock]
// except that it also accepts the block with [VM.AcceptBlock]. It does NOT wait
// for it to be executed; to do this automatically, set the [VM] to
// [snow.Bootstrapping].
//
// There is no longer any need to wrap the block as an [adaptor.Block] so it is
// returned in its raw form, unlike earlier steps in the consenus loop.
func (s *SUT) runConsensusLoopOnPreference(tb testing.TB, preference *blocks.Block, txs ...*types.Transaction) *blocks.Block {
	tb.Helper()
	b := s.createAndVerifyBlock(tb, preference, txs...)
	require.NoErrorf(tb, b.Accept(s.context(tb)), "%T.Accept()", b)
	return unwrap(tb, b)
}

// runConsensusLoop is a convenience wrapper for
// [SUT.runConsensusLoopOnPreference], using [SUT.lastAcceptedBlock] as the
// preference.
func (s *SUT) runConsensusLoop(tb testing.TB, txs ...*types.Transaction) *blocks.Block {
	tb.Helper()
	return s.runConsensusLoopOnPreference(tb, s.lastAcceptedBlock(tb), txs...)
}

// deployEscrow signs and runs a deploy tx for the escrow contract from
// s.wallet[0], in its own consensus block.
func (s *SUT) deployEscrow(tb testing.TB) common.Address {
	tb.Helper()
	ctx := s.context(tb)

	tx := s.wallet.SetNonceAndSign(tb, 0, &types.DynamicFeeTx{
		Gas:       1e6,
		GasFeeCap: big.NewInt(2 * params.GWei),
		Data:      escrow.CreationCode(),
	})
	block := s.runConsensusLoop(tb, tx)
	require.NoErrorf(tb, block.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted", block)
	require.Equalf(tb, tx.Hash(), block.Transactions()[0].Hash(), "%T.Transactions()[0].Hash()", block)

	return crypto.CreateAddress(s.wallet.Addresses()[0], tx.Nonce())
}

// depositToEscrow signs and runs a tx depositing depositVal to
// balances[recipient] on the escrow contract at escrowAddr, in its own
// consensus block.
func (s *SUT) depositToEscrow(tb testing.TB, escrowAddr, recipient common.Address, depositVal *big.Int) *blocks.Block {
	tb.Helper()
	ctx := s.context(tb)

	tx := s.wallet.SetNonceAndSign(tb, 0, &types.DynamicFeeTx{
		To:        &escrowAddr,
		Gas:       1e6,
		GasFeeCap: big.NewInt(2 * params.GWei),
		Data:      escrow.CallDataToDeposit(recipient),
		Value:     depositVal,
	})
	block := s.runConsensusLoop(tb, tx)
	require.NoErrorf(tb, block.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted", block)
	require.Equalf(tb, tx.Hash(), block.Transactions()[0].Hash(), "%T.Transactions()[0].Hash()", block)

	return block
}

func (s *SUT) stateAt(tb testing.TB, root common.Hash) *state.StateDB {
	tb.Helper()
	sdb, err := s.rawVM.exec.StateDB(root)
	require.NoErrorf(tb, err, "state.New(%#x, %T.StateCache())", root, s.rawVM.exec)
	return sdb
}

// verifySnapshot requires the snapshot to be enabled and asserts that it is
// fully generated and reproduces the last-executed state root.
func (s *SUT) verifySnapshot(tb require.TestingT) {
	snaps := s.rawVM.exec.Snapshot()
	require.NotNil(tb, snaps, "snapshot disabled")

	lastExecutedRoot := s.rawVM.exec.LastExecuted().PostExecutionStateRoot()
	assert.NoError(tb, snaps.Verify(lastExecutedRoot), "last executed snapshot root verification failed")
}

// requireSnapshotEventuallyVerified waits for background snapshot generation to
// finish and requires the snapshot to reproduce the last-executed state root.
func requireSnapshotEventuallyVerified(tb testing.TB, sut *SUT) {
	tb.Helper()
	require.EventuallyWithT(tb,
		func(c *assert.CollectT) {
			sut.verifySnapshot(c)
		},
		10*time.Second,      // timeout
		10*time.Millisecond, // polling interval
		"snapshot verification",
	)
}

// lastAcceptedBlock is a convenience wrapper for calling [VM.GetBlock] with
// the ID from [VM.LastAccepted] as an argument.
func (s *SUT) lastAcceptedBlock(tb testing.TB) *blocks.Block {
	tb.Helper()
	ctx := s.context(tb)
	id, err := s.LastAccepted(ctx)
	require.NoError(tb, err, "LastAccepted()")
	b, err := s.GetBlock(ctx, id)
	require.NoError(tb, err, "GetBlock(lastAcceptedID)")
	return unwrap(tb, b)
}

// unwrap is a convenience (un)wrapper for calling [adaptor.Block.Unwrap] after
// confirming the concrete type of `b`.
func unwrap(tb testing.TB, b snowman.Block) *blocks.Block {
	tb.Helper()
	switch b := b.(type) {
	case adaptor.Block[*blocks.Block]:
		return b.Unwrap()
	default:
		tb.Fatalf("snowman.Block of concrete type %T", b)
		return nil
	}
}

// assertBlockHashInvariants MUST NOT be called concurrently with
// [VM.AcceptBlock] as it depends on the last-accepted block. It also blocks
// until said block has finished execution.
func (s *SUT) assertBlockHashInvariants(ctx context.Context, t *testing.T) {
	t.Helper()
	t.Run("block_hash_invariants", func(t *testing.T) {
		b := s.lastAcceptedBlock(t)
		require.NoError(t, b.WaitUntilExecuted(ctx), "WaitUntilExecuted()")
		t.Logf("Last accepted (and executed) block: %d", b.Height())

		for num, want := range map[rpc.BlockNumber]common.Hash{
			rpc.BlockNumber(b.Number().Int64()): b.Hash(),
			rpc.LatestBlockNumber:               b.Hash(),               // Because we've waited until it's executed
			rpc.SafeBlockNumber:                 b.LastSettled().Hash(), // Safe from disk corruption, not re-org, as acceptance guarantees finality
			rpc.FinalizedBlockNumber:            b.LastSettled().Hash(), // Because we maintain label monotonicity
		} {
			t.Run(num.String(), func(t *testing.T) {
				got, err := s.Client.HeaderByNumber(ctx, big.NewInt(num.Int64()))
				require.NoErrorf(t, err, "%T.HeaderByNumber(%v)", s.Client, num)
				assert.Equalf(t, want, got.Hash(), "%T.HeaderByNumber(%v).Hash()", s.Client, num)
			})
		}

		// The RPC implementation doesn't use the database to resolve the block
		// labels above, so we still need to check them.
		assert.Equal(t, b.Hash(), rawdb.ReadHeadBlockHash(s.db), "rawdb.ReadHeadBlockHash() MUST reflect last-executed block")
		assert.Equal(t, b.LastSettled().Hash(), rawdb.ReadFinalizedBlockHash(s.db), "rawdb.ReadFinalizedBlockHash() MUST reflect last-settled block")
	})
}

func TestIntegration(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	testWaitForEvent := func(t *testing.T) {
		t.Helper()
		ev, err := sut.WaitForEvent(ctx)
		require.NoError(t, err)
		require.Equal(t, snowcommon.PendingTxs, ev)
	}

	waitForEvDone := make(chan struct{})
	go func() {
		defer close(waitForEvDone)
		t.Run("WaitForEvent_early_unblocks", testWaitForEvent)
	}()

	transfer := uint256.NewInt(42)
	recipient := common.Address{1, 2, 3, 4}
	const numTxs = 2
	for range numTxs {
		tx := sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        &recipient,
			Gas:       params.TxGas,
			GasFeeCap: big.NewInt(1),
			Value:     transfer.ToBig(),
		})
		sut.sendTxsAndWaitUntilPending(t, tx)
	}

	select {
	case <-waitForEvDone:
	case <-time.After(time.Second):
		t.Error("WaitForEvent() called before SendTx() did not unblock")
	}

	// Each tx sent to the VM can unblock at most 1 call to [VM.WaitForEvent] so
	// making an extra call proves that it returns due to pending txs already in
	// the mempool. Yes, the one above would be a sufficient extra, but it's
	// best to keep this logic self-contained, should the unblocking test be
	// removed.
	for range numTxs + 1 {
		t.Run("WaitForEvent_with_existing_txs", testWaitForEvent)
	}

	b := sut.runConsensusLoopOnPreference(t, sut.genesis)
	assert.Equal(t, sut.genesis.ID(), b.Parent(), "BuildBlock() builds on preference")
	require.Lenf(t, b.Transactions(), numTxs, "%T.Transactions()", b)

	require.NoError(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
	require.Lenf(t, b.Receipts(), numTxs, "%T.Receipts()", b)
	for i, r := range b.Receipts() {
		require.Equalf(t, types.ReceiptStatusSuccessful, r.Status, "%T.Receipts()[%d].Status", i, b)
	}

	t.Run("no_tx_replay", func(t *testing.T) {
		// If the tx-inclusion logic were broken then this would include the
		// transactions again, resulting in a FATAL in the execution loop due to
		// non-increasing nonce.
		b := sut.runConsensusLoopOnPreference(t, b)
		assert.Emptyf(t, b.Transactions(), "%T.Transactions()", b)
		require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
	})

	t.Run("post_execution_state", func(t *testing.T) {
		sdb := sut.stateAt(t, b.PostExecutionStateRoot())

		got := sdb.GetBalance(recipient)
		want := new(uint256.Int).Mul(transfer, uint256.NewInt(numTxs))
		require.Equalf(t, want, got, "%T.GetBalance(...)", sdb)
	})
}

// TestCanCreateContractSoftError verifies that a CanCreateContract rejection
// results in a failed receipt, not a fatal execution error.
func TestCanCreateContractSoftError(t *testing.T) {
	ctx, sut := newSUT(t, 1)

	stub := &libevmhookstest.Stub{
		CanCreateContractFn: func(*libevm.AddressContext, uint64, libevm.StateReader) (uint64, error) {
			return 0, errors.New("contract creation blocked")
		},
	}
	stub.Register(t)

	const gasLimit uint64 = 100_000
	tx := sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        nil, // contract creation
		Gas:       gasLimit,
		GasFeeCap: big.NewInt(1),
	})

	b := sut.runConsensusLoop(t, tx)
	require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
	require.Lenf(t, b.Receipts(), 1, "%T.Receipts()", b)

	r := b.Receipts()[0]
	assert.Equalf(t, types.ReceiptStatusFailed, r.Status, "%T.Status (contract creation should fail)", r)
	assert.Equalf(t, gasLimit, r.GasUsed, "%T.GasUsed == limit because CanCreateContract returns 0 gas remaining", r)

	// Verify the sender's nonce was incremented despite the failure.
	sdb := sut.stateAt(t, b.PostExecutionStateRoot())
	assert.Equalf(t, uint64(1), sdb.GetNonce(sut.wallet.Addresses()[0]), "%T.GetNonce([sender]) after blocked contract creation", sdb)
}

// TestCustomTransactionInclusion verifies that block building includes custom
// transactions.
func TestCustomTransactionInclusion(t *testing.T) {
	const initialBalance = params.Ether
	ctx, sut := newSUT(t, 1, options.Func[sutConfig](func(c *sutConfig) {
		for addr, acc := range c.genesis.Alloc {
			acc.Balance = big.NewInt(initialBalance)
			c.genesis.Alloc[addr] = acc
		}
	}))

	var (
		sender    = sut.wallet.Addresses()[0]
		receiver  = zeroAddr
		gasFeeCap = *uint256.NewInt(params.Wei)
	)
	const (
		sent     = 10
		received = 100
	)
	sut.hooks.Ops = []hookstest.Op{
		{
			Gas:       100_000,
			GasFeeCap: gasFeeCap,
			Burn: []hookstest.AccountDebit{
				{
					Address:    sender,
					Amount:     *uint256.NewInt(sent),
					MinBalance: *uint256.NewInt(sent),
				},
			},
		},
		{ // Invalid operation: receiver initially has no funds
			Gas:       150_000,
			GasFeeCap: gasFeeCap,
			Burn: []hookstest.AccountDebit{
				{
					Address:    receiver,
					Amount:     *uint256.NewInt(params.Wei),
					MinBalance: *uint256.NewInt(params.Wei),
				},
			},
		},
		{
			Gas:       200_000,
			GasFeeCap: gasFeeCap,
			Mint: []hookstest.AccountCredit{
				{
					Address: receiver,
					Amount:  *uint256.NewInt(received),
				},
			},
		},
	}

	b := sut.runConsensusLoop(t)
	assert.Equalf(t, uint64(300_000), b.Header().GasUsed, "%T.GasUsed after op inclusion", b)
	require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)

	// Verify nonces and balances are updated.
	accounts := []struct {
		name    string
		address common.Address
		nonce   uint64
		balance uint64
	}{
		{
			name:    "sender",
			address: sender,
			nonce:   1,
			balance: initialBalance - sent,
		},
		{
			name:    "receiver",
			address: receiver,
			nonce:   0, // only burning increments the nonce
			balance: received,
		},
	}
	sdb := sut.stateAt(t, b.PostExecutionStateRoot())
	for _, a := range accounts {
		assert.Equalf(t, a.nonce, sdb.GetNonce(a.address), "%T.GetNonce([%s])", sdb, a.name)
		assert.Equalf(t, uint256.NewInt(a.balance), sdb.GetBalance(a.address), "%T.GetBalance([%s])", sdb, a.name)
	}
}

// TestVerifyWhenBootstrapping verifies that verification is skipped during
// bootstrapping.
func TestVerifyWhenBootstrapping(t *testing.T) {
	op := hookstest.Op{
		ID:        ids.GenerateTestID(),
		Gas:       100_000,
		GasFeeCap: *uint256.NewInt(params.Wei),
	}
	ctx, sut := newSUT(t, 0, options.Func[sutConfig](func(c *sutConfig) {
		c.hooks.Ops = []hookstest.Op{op}
	}))

	blk := sut.buildAndParseBlock(t, sut.lastAcceptedBlock(t))

	// Sanity check that the op was included in the block.
	ops, err := sut.hooks.EndOfBlockOps(unwrap(t, blk).EthBlock())
	require.NoErrorf(t, err, "%T.EndOfBlockOps()", sut.hooks)
	require.Equal(t, []hook.Op{op.AsOp()}, ops, "ops included in block")

	// Mark the op invalid to distinguish whether [snowman.Block.Verify]
	// verifies the block ops.
	sut.hooks.InvalidOpIDs = set.Of(op.ID)

	tests := []struct {
		consensusState snow.State
		want           error
	}{
		{
			consensusState: snow.NormalOp,
			want:           errHashMismatch,
		},
		{
			consensusState: snow.Bootstrapping,
			want:           nil,
		},
	}
	for _, test := range tests {
		require.NoErrorf(t, sut.SetState(ctx, test.consensusState), "%T.SetState(%s)", sut, test.consensusState)
		t.Run(test.consensusState.String(), func(t *testing.T) {
			assert.ErrorIsf(t, blk.Verify(ctx), test.want, "%T.Verify()", blk)
		})
	}
}

// TestCustomGenesis ensures that a chain can build, verify, and accept blocks
// from valid custom genesis configurations.
func TestCustomGenesis(t *testing.T) {
	tests := []struct {
		name   string
		modify func(*core.Genesis)
	}{
		{
			name: "empty_chain_config",
			modify: func(g *core.Genesis) {
				g.Config = &params.ChainConfig{
					ChainID: big.NewInt(42),
				}
			},
		},
		{
			// A zero timestamp is common for existing genesis files.
			name: "zero_timestamp",
			modify: func(g *core.Genesis) {
				g.Timestamp = 0
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, sut := newSUT(t, 1, options.Func[sutConfig](func(c *sutConfig) {
				tt.modify(&c.genesis)
			}))
			for range 5 {
				sut.runConsensusLoop(t)
			}
		})
	}
}

func TestSemanticBlockChecks(t *testing.T) {
	const now = 1e6
	opt, _ := withVMTime(t, time.Unix(now, 0))
	ctx, sut := newSUT(t, 1, options.Func[sutConfig](func(c *sutConfig) {
		c.genesis.Timestamp = now
	}), opt)

	lastAccepted := sut.lastAcceptedBlock(t)
	tests := []struct {
		name           string
		parentHash     common.Hash // defaults to lastAccepted Hash if zero
		acceptedHeight bool        // if true, block height == lastAccepted.Height(); else +1
		time           uint64      // defaults to `now` if zero
		receipts       types.Receipts
		wantErr        error
	}{
		{
			name:       "unknown_parent",
			parentHash: common.Hash{1},
			wantErr:    errUnknownParent,
		},
		{
			name:           "already_finalized",
			acceptedHeight: true,
			wantErr:        errBlockHeightTooLow,
		},
		{
			name:    "block_time_under_minimum",
			time:    saeparams.TauSeconds - 1,
			wantErr: errBlockTimeUnderMinimum,
		},
		{
			name:    "block_time_before_parent",
			time:    lastAccepted.BuildTime() - 1,
			wantErr: errBlockTimeBeforeParent,
		},
		{
			name:    "block_time_after_maximum",
			time:    now + maxFutureBlockSeconds + 1,
			wantErr: errBlockTimeAfterMaximum,
		},
		{
			name: "hash_mismatch",
			receipts: types.Receipts{
				&types.Receipt{}, // Unexpected receipt
			},
			wantErr: errHashMismatch,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.parentHash == (common.Hash{}) {
				tt.parentHash = common.Hash(lastAccepted.ID())
			}
			height := lastAccepted.Height()
			if !tt.acceptedHeight {
				height++
			}
			if tt.time == 0 {
				tt.time = now
			}

			ethB := types.NewBlock(
				&types.Header{
					ParentHash: tt.parentHash,
					Number:     new(big.Int).SetUint64(height),
					Time:       tt.time,
				},
				nil, // txs
				nil, // uncles
				tt.receipts,
				saetest.TrieHasher(),
			)
			b := blockstest.NewBlock(t, ethB, nil, nil)
			require.ErrorIs(t, sut.rawVM.VerifyBlock(ctx, nil, b), tt.wantErr, "VerifyBlock()")
		})
	}
}

func requireReceiveTx(tb testing.TB, nodes []*SUT, txHash common.Hash) {
	tb.Helper()
	for _, sut := range nodes {
		assert.Eventuallyf(tb, func() bool {
			return sut.rawVM.mempool.Has(ids.ID(txHash))
		}, 5*time.Second, 100*time.Millisecond, "tx %x not gossiped to node %s", txHash, sut.NodeID())
	}
	if tb.Failed() {
		tb.FailNow()
	}
}

func requireNotReceiveTx(tb testing.TB, nodes []*SUT, txHash common.Hash) {
	tb.Helper()
	for _, sut := range nodes {
		assert.False(tb, sut.rawVM.mempool.Has(ids.ID(txHash)), "tx %x was gossiped to node %s", txHash, sut.NodeID())
	}
	if tb.Failed() {
		tb.FailNow()
	}
}

// TestMempoolMinTip asserts that the mempool rejects non-local transactions
// with a gas tip cap below [legacypool.Config.PriceLimit].
func TestMempoolMinTip(t *testing.T) {
	const priceLimit = 2 // differs from [legacypool.DefaultConfig]
	tests := []struct {
		name    string
		tip     int64
		wantErr error
	}{
		{
			name:    "below_limit",
			tip:     priceLimit - 1,
			wantErr: txpool.ErrUnderpriced,
		},
		{
			name: "at_limit",
			tip:  priceLimit,
		},
	}

	_, sut := newSUT(t, uint(len(tests)), options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.MempoolConfig.PriceLimit = priceLimit
	}))
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tx := sut.wallet.SetNonceAndSign(t, i, &types.DynamicFeeTx{
				To:        &common.Address{},
				Gas:       params.TxGas,
				GasTipCap: big.NewInt(tt.tip),
				GasFeeCap: big.NewInt(priceLimit),
			})
			const (
				isLocal = false
				sync    = false
			)
			errs := sut.rawVM.mempool.Pool.Add([]*types.Transaction{tx}, isLocal, sync)
			require.Len(t, errs, 1, "len(TxPool.Add())")
			require.ErrorIs(t, errs[0], tt.wantErr, "TxPool.Add()[0]")
		})
	}
}

func TestGossip(t *testing.T) {
	n := newNetworkedSUTs(t, 2, 2)

	api := n.nonValidators[0]
	tx := api.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
		To:        &common.Address{},
		Gas:       params.TxGas,
		GasTipCap: big.NewInt(1),
		GasFeeCap: big.NewInt(1),
		Value:     big.NewInt(1),
	})
	api.mustSendTx(t, tx)
	requireReceiveTx(t, n.validators, tx.Hash())
	requireNotReceiveTx(t, n.nonValidators[1:], tx.Hash())
}

var errInjectedRead = errors.New("injected read failure")

type corruptableHeightIndex struct {
	database.HeightIndex

	mu        sync.RWMutex
	corrupted set.Set[uint64]
}

// corrupt makes future reads of height fail with [errInjectedRead].
func (c *corruptableHeightIndex) corrupt(height uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.corrupted.Add(height)
}

func (c *corruptableHeightIndex) Get(height uint64) ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if c.corrupted.Contains(height) {
		return nil, errInjectedRead
	}
	return c.HeightIndex.Get(height)
}

func TestBlockSources(t *testing.T) {
	opt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	xdb := &corruptableHeightIndex{HeightIndex: saetest.NewHeightIndexDB()}
	ctx, sut := newSUT(t, 1, opt, withExecResultsDB(xdb))

	genesis := sut.lastAcceptedBlock(t)
	// Once a block is settled, its ancestors are only accessible from the
	// database.
	corrupted := sut.runConsensusLoop(t)
	onDisk := sut.runConsensusLoop(t)
	settled := sut.runConsensusLoop(t)
	vmTime.AdvanceToSettle(ctx, t, settled)
	unsettled := sut.runConsensusLoop(t)
	require.NoErrorf(t, unsettled.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", unsettled)

	verified := sut.createAndVerifyBlock(t, unsettled)
	unverified := sut.buildAndParseBlock(t, unwrap(t, verified))

	xdb.corrupt(corrupted.Height())
	tests := []struct {
		name            string
		block           *blocks.Block
		wantGetBlockErr testerr.Want
		wantSourceOK    bool
	}{
		{"genesis", genesis, nil, true},
		{"corrupted", corrupted, testerr.Is(errInjectedRead), true /*sources don't read execution results*/},
		{"on_disk", onDisk, nil, true},
		{"settled_in_memory", settled, nil, true},
		{"unsettled", unsettled, nil, true},
		{"verified", unwrap(t, verified), nil, true},
		{"unverified", unwrap(t, unverified), testerr.Equals(database.ErrNotFound), false},
	}

	ethBlockSrc := ethBlockSource(sut.rawVM.consensusCritical, sut.db)
	headerSrc := headerSource(sut.rawVM.consensusCritical, sut.db)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Run("GetBlock", func(t *testing.T) {
				got, err := sut.GetBlock(ctx, tt.block.ID())
				if diff := testerr.Diff(err, tt.wantGetBlockErr); diff != "" {
					t.Fatalf("GetBlock(...) %s", diff)
				}
				if tt.wantGetBlockErr != nil {
					return
				}
				if diff := cmp.Diff(tt.block, unwrap(t, got), blocks.CmpOpt()); diff != "" {
					t.Errorf("GetBlock(...) diff (-want +got):\n%s", diff)
				}
			})

			opts := cmp.Options{
				cmputils.Blocks(),
				cmputils.Headers(),
				cmpopts.EquateEmpty(),
			}
			t.Run("EthBlockSource", func(t *testing.T) {
				got, gotOK := ethBlockSrc(tt.block.Hash(), tt.block.NumberU64())
				require.Equalf(t, tt.wantSourceOK, gotOK, "%T.ethBlockSource(...)", sut.rawVM)
				if !tt.wantSourceOK {
					return
				}
				if diff := cmp.Diff(tt.block.EthBlock(), got, opts); diff != "" {
					t.Errorf("%T.ethBlockSource(...) diff (-want +got)\n%s", sut.rawVM, diff)
				}
			})
			t.Run("HeaderSource", func(t *testing.T) {
				got, gotOK := headerSrc(tt.block.Hash(), tt.block.NumberU64())
				require.Equalf(t, tt.wantSourceOK, gotOK, "%T.headerSource(...)", sut.rawVM)
				if !tt.wantSourceOK {
					return
				}
				if diff := cmp.Diff(tt.block.Header(), got, opts); diff != "" {
					t.Errorf("%T.headerSource(...) diff (-want +got)\n%s", sut.rawVM, diff)
				}
			})
		})
	}
}

func TestSettledGasTime(t *testing.T) {
	const target = 1e7
	opt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	ctx, sut := newSUT(t, 1, opt, options.Func[sutConfig](func(c *sutConfig) {
		c.hooks.Target = target
	}))

	const numBlocks = 100
	rng := rand.New(rand.NewPCG(0, 0)) //#nosec G404 -- Reproducibility is useful for tests
	bs := make([]*blocks.Block, 0, numBlocks+1)
	bs = append(bs, sut.genesis)
	for range numBlocks {
		b := sut.runConsensusLoop(t, sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        nil, // contract creation
			Gas:       params.TxGasContractCreation,
			GasFeeCap: big.NewInt(1),
		}))
		if rng.Int32N(2) == 0 {
			vmTime.AdvanceToSettle(ctx, t, b)
		}
		bs = append(bs, b)
	}

	for i, b := range bs {
		if i == 0 {
			continue // genesis block has no [hook.SettledBy] struct.
		}
		settledHeight := hook.SettledHeight(sut.hooks, b.Header())
		settledBlock := bs[settledHeight]

		want := settledBlock.ExecutedByGasTime()
		got, err := hook.SettledGasTime(sut.hooks, settledBlock.Header(), b.Header())
		require.NoErrorf(t, err, "SettledGasTime() for block %d (settled height %d)", b.Height(), settledHeight)
		if diff := cmp.Diff(want, got, gastime.CmpOpt()); diff != "" {
			t.Errorf("SettledGasTime() for block %d (settled at height %d) diff (-want +got):\n%s", b.Height(), settledHeight, diff)
		}
	}
}

// TestDuplicateVerify verifies that having two in-memory instances of the same
// block doesn't corrupt the VM, regardless of which is accepted.
func TestDuplicateVerify(t *testing.T) {
	tests := []struct {
		name        string
		acceptIndex int
	}{
		{
			name:        "accept_first",
			acceptIndex: 0,
		},
		{
			name:        "accept_second",
			acceptIndex: 1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx, sut := newSUT(t, 0)

			first := sut.buildAndParseBlock(t, sut.lastAcceptedBlock(t))
			second, err := sut.ParseBlock(ctx, first.Bytes())
			require.NoError(t, err, "%T.ParseBlock(BuildBlock().Bytes())", sut.ChainVM)
			blks := []snowman.Block{first, second}

			// Consensus may call [block.WithVerifyContext.VerifyWithContext] on
			// multiple instances of the same block. [VM.consensusCritical]
			// isn't overridden, so the first instance verified is the one kept
			// in the map.
			for _, blk := range blks {
				b := blk.(block.WithVerifyContext)
				require.NoErrorf(t,
					b.VerifyWithContext(ctx, &block.Context{}),
					"%T.VerifyWithContext()",
					blk,
				)
			}

			parent := blks[test.acceptIndex]
			require.NoErrorf(t, sut.SetPreference(ctx, parent.ID()), "%T.SetPreference([duplicated block's ID])", sut.ChainVM)
			child, err := sut.BuildBlock(ctx)
			require.NoErrorf(t, err, "%T.BuildBlock() with duplicated block as preference", sut.ChainVM)
			// Loads the parent from [VM.consensusCritical].
			require.NoErrorf(t, child.Verify(ctx), "%T.Verify() child of duplicated block", child)

			// Accepting parent and child adds them to the execution queue.
			require.NoError(t, parent.Accept(ctx), "parent.Accept()")
			require.NoError(t, child.Accept(ctx), "child.Accept()")

			// Inside the executor, execution results are read from
			// [blocks.Block.ParentBlock]. When the ancestry differs from the
			// accepted instance, a naive implementation would block child's
			// execution forever.
			childRaw := unwrap(t, child)
			require.NoErrorf(t, childRaw.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", childRaw)
		})
	}
}

// TestSnapshotGenerationSpansDiskLayerMoves generates the snapshot of a VM
// while it accepts blocks. The snapshot MUST eventually verify against the
// executed state, even though blocks are moving the disk layer onto a state
// that consensus no longer needs.
func TestSnapshotGenerationSpansDiskLayerMoves(t *testing.T) {
	t.Parallel()

	// An account with storage that no transaction touches, so only the
	// snapshot generator opens its storage trie.
	var (
		storageAddr = common.Address{'s', 't', 'o', 'r', 'a', 'g', 'e'}
		storageSlot = common.Hash{1}
		storageVal  = common.Hash{1}
	)
	storageRoot := storageTrieRoot(t, storageSlot, storageVal)

	timeOpt, vmTime := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	ctx, sut := newSUT(t, 1, timeOpt, withSnapshot(), options.Func[sutConfig](func(c *sutConfig) {
		c.genesis.Alloc[storageAddr] = types.Account{
			Storage: map[common.Hash]common.Hash{storageSlot: storageVal},
			Balance: big.NewInt(1),
		}
		// This is a gross hack to emulate a slow snapshot generation. By
		// returning an error when reading the storage root, the snapshot
		// generation will halt until the disk root moves.
		//
		// TODO(StephenButtolph): Figure out a way to simulate slow snapshot
		// generation without relying on implementation details of the snapshot
		// or being racy.
		c.db = saetest.NewUnreadableOnceDB(memdb.New(), storageRoot[:])
	}))

	// While generating, the snapshot keeps only 8 diff layers, so the 9th
	// block moves the disk layer to block 1's state. Since each block settles
	// the prior block, SAE no longer needs block 1's state. But it MUST still
	// be held to support snapshot generation.
	//
	// Unfortunely, libevm doesn't expose 8 as a constant. It is hard-coded in
	// the snapshot implementation here:
	// https://github.com/ava-labs/libevm/blob/80edd419ae21fa745accad9f528a190b1f81c7c7/core/state/snapshot/snapshot.go#L396-L398
	const numBlocks = 8 + 1
	for range numBlocks {
		b := sut.runConsensusLoop(t, sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
			To:        &common.Address{},
			Gas:       params.TxGas,
			GasFeeCap: big.NewInt(1),
		}))
		require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted()", b)
		vmTime.AdvanceToSettle(ctx, t, b)
	}

	requireSnapshotEventuallyVerified(t, sut)
}

// storageTrieRoot returns the root of a storage trie holding only the given
// slot.
func storageTrieRoot(tb testing.TB, slot, value common.Hash) common.Hash {
	tb.Helper()

	raw := common.TrimLeftZeroes(value[:])
	encoded, err := rlp.EncodeToBytes(raw)
	require.NoErrorf(tb, err, "rlp.EncodeToBytes(%#x)", raw)
	st := trie.NewStackTrie(nil)
	require.NoErrorf(tb, st.Update(crypto.Keccak256(slot[:]), encoded), "%T.Update()", st)
	return st.Hash()
}

// transferTx returns a minimal signed transfer from the wallet account.
func (s *SUT) transferTx(tb testing.TB, account int) *types.Transaction {
	tb.Helper()
	return s.wallet.SetNonceAndSign(tb, account, &types.DynamicFeeTx{
		To:        &common.Address{},
		Gas:       params.TxGas,
		GasFeeCap: big.NewInt(1),
	})
}

func TestBuildOnUnsettledParent(t *testing.T) {
	var revokedAddr atomic.Pointer[common.Address]
	admitOpt := withAdmitTransaction(func(
		from common.Address,
		_ *types.Transaction,
		_ hook.SettledView,
	) error {
		if r := revokedAddr.Load(); r != nil && from == *r {
			return errors.New("sender revoked")
		}
		return nil
	})
	timeOpt, _ := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	_, sut := newSUT(t, 2, timeOpt, admitOpt)

	const (
		revoked = 0
		other   = 1
	)
	parent := sut.runConsensusLoop(t, sut.transferTx(t, revoked))
	revokedAddr.Store(&sut.wallet.Addresses()[revoked])

	// Building and verifying replay the parent, which admission now rejects.
	b := sut.runConsensusLoop(t, sut.transferTx(t, other))
	require.Less(t, b.LastSettled().Height(), parent.Height(), "parent MUST be unsettled")
}

func TestMempoolAdmitsAgainstNextSettledBlock(t *testing.T) {
	var seenHeight atomic.Uint64
	admitOpt := withAdmitTransaction(func(
		_ common.Address,
		_ *types.Transaction,
		settled hook.SettledView,
	) error {
		seenHeight.Store(settled.Header.Number.Uint64())
		return nil
	})
	timeOpt, clock := withVMTime(t, time.Unix(saeparams.TauSeconds, 0))
	ctx, sut := newSUT(t, 1, timeOpt, admitOpt)

	b := sut.runConsensusLoop(t, sut.transferTx(t, 0))
	require.NoError(t, b.WaitUntilExecuted(ctx), "WaitUntilExecuted()")
	require.NoError(t, sut.SetPreference(ctx, b.ID()), "SetPreference()")
	// b has executed, but a block built now could not settle it yet.
	clock.Advance(saeparams.Tau - time.Second)

	// The sentinel fails the assertions below if the mempool skips the hook.
	seenHeight.Store(math.MaxUint64)
	sut.mustSendTx(t, sut.transferTx(t, 0))
	require.Zero(t, seenHeight.Load(), "settled height while the preference is executed but unsettled")

	clock.AdvanceToSettle(ctx, t, b)
	seenHeight.Store(math.MaxUint64)
	sut.mustSendTx(t, sut.transferTx(t, 0))
	require.Equal(t, b.Height(), seenHeight.Load(), "settled height once the preference can settle")
}

func TestMempoolSkipsAdmissionBeforeTau(t *testing.T) {
	admitOpt := withAdmitTransaction(func(
		common.Address,
		*types.Transaction,
		hook.SettledView,
	) error {
		return errors.New("rejected")
	})
	timeOpt, _ := withVMTime(t, time.Unix(saeparams.TauSeconds-1, 0))
	_, sut := newSUT(t, 1, timeOpt, admitOpt)

	sut.mustSendTx(t, sut.transferTx(t, 0))
}
