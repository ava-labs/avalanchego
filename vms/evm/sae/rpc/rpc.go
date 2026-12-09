// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package rpc converts an SAE VM into forms suitable for backing [ethapi],
// [tracers], and [filters] packages, and for providing other [rpc] namespaces
// (e.g. web3 and net).
package rpc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"time"

	"github.com/ava-labs/libevm/accounts"
	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/eth/filters"
	"github.com/ava-labs/libevm/event"
	"github.com/ava-labs/libevm/params"
	"github.com/ava-labs/libevm/rpc"

	"github.com/ava-labs/avalanchego/network/p2p"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/gasprice"
	"github.com/ava-labs/avalanchego/vms/evm/hook"
	"github.com/ava-labs/avalanchego/vms/evm/saedb"
	"github.com/ava-labs/avalanchego/vms/evm/saexec"
	"github.com/ava-labs/avalanchego/vms/evm/txgossip"
)

// A Chain provides the consensus and execution state required to serve RPC
// requests.
type Chain interface {
	// Static and configuration
	Logger() logging.Logger
	Hooks() hook.Points
	ChainConfig() *params.ChainConfig

	// Consensus and block-building
	Peers() *p2p.Peers
	Mempool() *txgossip.Set
	blocks.Chain
	ChainContext() core.ChainContext

	// Execution results and replay
	saedb.StateDBOpener
	RecentReceipt(context.Context, common.Hash) (*saexec.Receipt, bool, error)
	NewBlock(eth *types.Block, parent, lastSettled *blocks.Block) (*blocks.Block, error)

	// Subscriptions
	SubscribeAcceptedBlocks(chan<- *blocks.Block) event.Subscription
	SubscribeChainEvent(chan<- core.ChainEvent) event.Subscription
	SubscribeChainHeadEvent(chan<- core.ChainHeadEvent) event.Subscription
	SubscribeLogsEvent(chan<- []*types.Log) event.Subscription
}

// Config controls which JSON-RPC APIs are enabled and their resource limits.
type Config struct {
	// APIs are the [API]s to register. Methods of an absent API are not served,
	// returning a "method not found" error instead. See [DefaultAPIs].
	APIs set.Set[API]
	// Extensions are [API]s provided by the VM, served like the built-in ones.
	Extensions []Extension

	// Resource limits
	BlocksPerBloomSection uint64
	CallTimeout           time.Duration // per call or batch; 0 = no limit
	GasCap                uint64
	BatchRequestLimit     uint64 // 0 = no limit
	MaxBlocksPerRequest   uint64 // maximum number of blocks per eth_getLogs request; 0 = no limit

	// Transaction submission
	TxFeeCap            float64 // 0 = no cap
	AllowUnprotectedTxs bool

	ResolvePendingToLastExecuted bool
}

var (
	// ErrBatchRequestLimitTooLarge means [Config.BatchRequestLimit] overflows an int.
	ErrBatchRequestLimitTooLarge = errors.New("batch request limit exceeds max")
	// ErrUnknownAPI means [Config.APIs] contains an API that doesn't exist.
	ErrUnknownAPI = errors.New("unknown API")
)

// An Extension is a VM-specific JSON-RPC service, enabled through
// [Config.APIs] like a built-in [API].
type Extension struct {
	API       API
	Namespace string
	Receiver  any // exported methods are served as <Namespace>_<method>
}

// Verify checks that all values in c are within usable bounds.
func (c Config) Verify() error {
	if c.BatchRequestLimit > math.MaxInt {
		return fmt.Errorf("%w: %d > %d", ErrBatchRequestLimitTooLarge, c.BatchRequestLimit, math.MaxInt)
	}
	known := AllAPIs()
	for _, e := range c.Extensions {
		known.Add(e.API)
	}
	for a := range c.APIs {
		if !known.Contains(a) {
			return fmt.Errorf("%w: %q", ErrUnknownAPI, a)
		}
	}
	return nil
}

// A Provider provides an [rpc.Server] along with the raw geth backends that
// handle the RPC requests.
type Provider struct {
	backend *backend
	server  *rpc.Server
	filter  *filters.FilterAPI
}

// New constructs a new [Provider].
func New(chain Chain, config Config) (*Provider, error) {
	if err := config.Verify(); err != nil {
		return nil, err
	}

	price, err := gasprice.NewEstimator(&estimatorBackend{chain}, chain.Logger(), gasprice.DefaultConfig())
	if err != nil {
		return nil, fmt.Errorf("gasprice.NewEstimator(...): %v", err)
	}

	replaySlots := max(1, runtime.GOMAXPROCS(0)-1)
	chainIdx := chainIndexer{chain}
	override := bloomOverrider{chain}

	back := &backend{
		chain,
		config,
		// An empty account manager provides graceful errors for signing RPCs
		// (e.g. eth_sign) instead of nil-pointer panics. No actual account
		// functionality is expected.
		accounts.NewManager(&accounts.Config{}),
		price,
		chain.Mempool(),
		chainIdx,
		override,
		make(chan struct{}, replaySlots),
		newBloomIndexer(
			// TODO(alarso16): if we are state syncing, we need to provide the
			// first block available to the indexer via
			// [core.ChainIndexer.AddCheckpoint].
			chain.DB(),
			chainIdx,
			override,
			config.BlocksPerBloomSection,
		),
	}

	filter := filters.NewFilterAPI(
		filters.NewFilterSystem(filterBackend{back}, filters.Config{}),
		false, /*isLightClient*/
	)
	srv, err := back.server(filter)
	if err != nil {
		filters.CloseAPI(filter)
		return nil, errors.Join(err, back.close())
	}

	return &Provider{back, srv, filter}, nil
}

var _ io.Closer = (*Provider)(nil)

// Close releases all resources in use by the [GethBackends], and stops the
// [Provider.Server].
func (p *Provider) Close() error {
	filters.CloseAPI(p.filter)
	p.server.Stop()
	return p.backend.close()
}
