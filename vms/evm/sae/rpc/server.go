// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package rpc

import (
	"fmt"
	"net/http"

	"github.com/ava-labs/libevm/eth/filters"
	"github.com/ava-labs/libevm/libevm/debug"
	"github.com/ava-labs/libevm/libevm/ethapi"
	"github.com/ava-labs/libevm/rpc"

	// Force-load tracer engines to trigger registration of the JS and native
	// (e.g. "callTracer") tracers available to debug_trace* APIs.
	_ "github.com/ava-labs/libevm/eth/tracers/js"
	_ "github.com/ava-labs/libevm/eth/tracers/native"

	"github.com/ava-labs/avalanchego/utils/set"
)

// JSON-RPC namespaces shared by more than one [apiService].
const (
	ethNamespace   = "eth"
	debugNamespace = "debug"
)

// An API is a named group of JSON-RPC methods that a node MAY serve, see
// [Config.APIs]. Groups can't align with the JSON-RPC namespaces for security
// and compatibility reasons with existing APIs :(.
type API string

// Every available [API]. The methods each one carries are listed alongside its
// registration in [apiServices].
const (
	APIWeb3         API = "web3"
	APINet          API = "net"
	APITxPool       API = "txpool"
	APIPrice        API = "price"
	APIChain        API = "chain"
	APITx           API = "tx"
	APISubscription API = "subscription"
	APIFilter       API = "filter"
	APILogs         API = "logs"
	APIAvalanche    API = "avalanche"
	APIDB           API = "db"
	APIProfile      API = "profile"
	APITrace        API = "trace"
)

// AllAPIs returns every [API].
func AllAPIs() set.Set[API] {
	all := set.NewSet[API](len(apiServices))
	for _, s := range apiServices {
		all.Add(s.name)
	}
	return all
}

// DefaultAPIs returns the [API]s served when an operator doesn't configure
// [Config.APIs] (those with [apiService.defaultOn])).
func DefaultAPIs() set.Set[API] {
	d := set.NewSet[API](len(apiServices))
	for _, s := range apiServices {
		if s.defaultOn {
			d.Add(s.name)
		}
	}
	return d
}

// An apiService constructs the receiver registered for a single [API].
type apiService struct {
	name      API
	namespace string
	defaultOn bool
	receiver  func(b *backend, filter *filters.FilterAPI, events *filters.EventSystem) any
}

// apiServices is every registerable service. Enabling an [API] registers every
// service with that name.
//
// Standard Ethereum APIs are documented at: https://ethereum.org/developers/docs/apis/json-rpc
// geth-specific APIs are documented at: https://geth.ethereum.org/docs/interacting-with-geth/rpc
var apiServices = []apiService{
	{
		// Standard Ethereum node APIs:
		// - web3_clientVersion
		// - web3_sha3
		name: APIWeb3, namespace: "web3", defaultOn: true,
		receiver: func(*backend, *filters.FilterAPI, *filters.EventSystem) any { return newWeb3API() },
	},
	{
		// Standard Ethereum node APIs:
		// - net_listening
		// - net_peerCount
		// - net_version
		name: APINet, namespace: "net", defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any {
			return newNetAPI(b.Peers(), b.ChainConfig().ChainID.Uint64())
		},
	},
	{
		// geth-specific APIs:
		// - txpool_content
		// - txpool_contentFrom
		// - txpool_inspect
		// - txpool_status
		name: APITxPool, namespace: "txpool", defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any { return ethapi.NewTxPoolAPI(b) },
	},
	{
		// Standard Ethereum node APIs:
		// - eth_gasPrice
		// - eth_maxPriorityFeePerGas
		// - eth_feeHistory
		// - eth_syncing
		name: APIPrice, namespace: ethNamespace, defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any { return ethapi.NewEthereumAPI(b) },
	},
	{
		// Standard Ethereum node APIs:
		// - eth_blockNumber
		// - eth_call
		// - eth_chainId
		// - eth_estimateGas
		// - eth_getBalance
		// - eth_getBlockByHash
		// - eth_getBlockByNumber
		// - eth_getCode
		// - eth_getProof
		// - eth_getStorageAt
		// - eth_getUncleByBlockHashAndIndex
		// - eth_getUncleByBlockNumberAndIndex
		// - eth_getUncleCountByBlockHash
		// - eth_getUncleCountByBlockNumber
		//
		// Geth-specific APIs:
		// - eth_createAccessList
		// - eth_getHeaderByHash
		// - eth_getHeaderByNumber
		//
		// Undocumented APIs:
		// - eth_getBlockReceipts
		name: APIChain, namespace: ethNamespace, defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any {
			return &blockChainAPI{ethapi.NewBlockChainAPI(b), b}
		},
	},
	{
		// Standard Ethereum node APIs:
		// - eth_getBlockTransactionCountByHash
		// - eth_getBlockTransactionCountByNumber
		// - eth_getTransactionByBlockHashAndIndex
		// - eth_getTransactionByBlockNumberAndIndex
		// - eth_getTransactionByHash
		// - eth_getTransactionCount
		// - eth_getTransactionReceipt
		// - eth_sendRawTransaction
		// - eth_sendTransaction
		// - eth_sign
		// - eth_signTransaction
		//
		// Undocumented APIs:
		// - eth_fillTransaction
		// - eth_getRawTransactionByBlockHashAndIndex
		// - eth_getRawTransactionByBlockNumberAndIndex
		// - eth_getRawTransactionByHash
		// - eth_pendingTransactions
		// - eth_resend
		name: APITx, namespace: ethNamespace, defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any {
			return immediateReceipts{b.RecentReceipt, ethapi.NewTransactionAPI(b, new(ethapi.AddrLocker))}
		},
	},
	{
		// geth-specific APIs:
		// - eth_subscribe
		//  - newHeads
		//  - newPendingTransactions
		//  - logs
		name: APISubscription, namespace: ethNamespace, defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, events *filters.EventSystem) any {
			return &subscriptionAPI{b, events}
		},
	},
	{
		// Avalanche-custom eth extensions:
		// - eth_subscribe
		//  - newAcceptedTransactions
		name: APISubscription, namespace: ethNamespace, defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any { return &customSubscriptionAPI{b} },
	},
	{
		// Standard Ethereum node APIs:
		// - eth_getFilterChanges
		// - eth_getFilterLogs
		// - eth_newBlockFilter
		// - eth_newFilter
		// - eth_newPendingTransactionFilter
		// - eth_uninstallFilter
		name: APIFilter, namespace: ethNamespace, defaultOn: true,
		receiver: func(_ *backend, filter *filters.FilterAPI, _ *filters.EventSystem) any {
			return &pollingFilterAPI{filter}
		},
	},
	{
		// Standard Ethereum node APIs:
		// - eth_getLogs
		name: APILogs, namespace: ethNamespace, defaultOn: true,
		receiver: func(b *backend, filter *filters.FilterAPI, _ *filters.EventSystem) any { return &logsAPI{filter, b} },
	},
	{
		// Avalanche-custom eth extensions:
		// - eth_baseFee
		// - eth_callDetailed
		// - eth_getChainConfig
		// - eth_suggestPriceOptions
		name: APIAvalanche, namespace: ethNamespace, defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any { return &customAPI{b} },
	},
	{
		// geth-specific APIs:
		// - debug_chaindbCompact
		// - debug_chaindbProperty
		// - debug_dbAncient
		// - debug_dbAncients
		// - debug_dbGet
		// - debug_getRawBlock
		// - debug_getRawHeader
		// - debug_getRawReceipts
		// - debug_getRawTransaction
		// - debug_printBlock
		// - debug_setHead          (no-op, logs info)
		name: APIDB, namespace: debugNamespace, // raw database access
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any { return ethapi.NewDebugAPI(b) },
	},
	{
		// geth-specific APIs:
		// - debug_blockProfile
		// - debug_cpuProfile
		// - debug_freeOSMemory
		// - debug_gcStats
		// - debug_goTrace
		// - debug_memStats
		// - debug_mutexProfile
		// - debug_setBlockProfileRate
		// - debug_setGCPercent
		// - debug_setMutexProfileFraction
		// - debug_stacks
		// - debug_startCPUProfile
		// - debug_startGoTrace
		// - debug_stopCPUProfile
		// - debug_stopGoTrace
		// - debug_verbosity
		// - debug_vmodule
		// - debug_writeBlockProfile
		// - debug_writeMemProfile
		// - debug_writeMutexProfile
		name: APIProfile, namespace: debugNamespace, // process introspection
		receiver: func(*backend, *filters.FilterAPI, *filters.EventSystem) any { return debug.Handler },
	},
	{
		// geth-specific APIs:
		// - debug_intermediateRoots
		// - debug_standardTraceBadBlockToFile
		// - debug_standardTraceBlockToFile
		// - debug_traceBadBlock
		// - debug_traceBlock
		// - debug_traceBlockByHash
		// - debug_traceBlockByNumber
		// - debug_traceBlockFromFile
		// - debug_traceCall
		// - debug_subscribe
		//  - traceChain // TODO(JonathanOppenheimer): test this RPC
		// - debug_traceTransaction
		name: APITrace, namespace: debugNamespace, defaultOn: true,
		receiver: func(b *backend, _ *filters.FilterAPI, _ *filters.EventSystem) any { return newTracerAPI(b) },
	},
}

// Server returns the [rpc.Server] that serves every enabled [API]. It is
// stopped by [Provider.Close].
func (p *Provider) Server() *rpc.Server {
	return p.server
}

// HTTPHandler returns the handler for JSON-RPC over HTTP, serving every enabled
// [API] with per-request response headers added.
func (p *Provider) HTTPHandler() http.Handler {
	return withResponseHeaders(p.server)
}

// WebsocketHandler returns the handler for JSON-RPC over websockets, serving
// every enabled [API] to connections from allowedOrigins.
func (p *Provider) WebsocketHandler(allowedOrigins []string) http.Handler {
	return p.server.WebsocketHandler(allowedOrigins)
}

func (b *backend) server(filter *filters.FilterAPI, events *filters.EventSystem) (*rpc.Server, error) {
	// Taken as the default from geth / libevm's `node.DefaultConfig`.
	const batchResponseMaxSize = 25 * 1000 * 1000 // 25 MB

	s := rpc.NewServer()
	s.SetBatchLimits(int(b.config.BatchRequestLimit), batchResponseMaxSize) // #nosec G115 -- [Config.Verify], bounds-checks against math.MaxInt
	s.SetCallTimeout(b.config.CallTimeout)
	for _, svc := range apiServices {
		if !b.config.APIs.Contains(svc.name) {
			continue
		}
		r := svc.receiver(b, filter, events)
		if err := s.RegisterName(svc.namespace, r); err != nil {
			return nil, fmt.Errorf("%T.RegisterName(%q, %T): %v", s, svc.namespace, r, err)
		}
	}
	return s, nil
}
