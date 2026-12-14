// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package saexec provides the execution module of [Streaming Asynchronous
// Execution] (SAE).
//
// [Streaming Asynchronous Execution]: https://github.com/avalanche-foundation/ACPs/tree/main/ACPs/194-streaming-asynchronous-execution
package saexec

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/ethdb"
	"github.com/ava-labs/libevm/event"
	"github.com/ava-labs/libevm/libevm/eventual"
	"github.com/ava-labs/libevm/params"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/ava-labs/avalanchego/cache/lru"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/vms/evm/blocks"
	"github.com/ava-labs/avalanchego/vms/evm/hook"
	"github.com/ava-labs/avalanchego/vms/evm/saedb"

	saetypes "github.com/ava-labs/avalanchego/vms/evm/types"
)

var _ saedb.StateDBOpener = (*Executor)(nil)

// An Executor accepts and executes a [blocks.Block] FIFO queue.
type Executor struct {
	*saedb.Tracker
	done  chan struct{}
	log   logging.Logger
	hooks hook.Points

	queue        chan queuedBlock
	queueErr     atomic.Pointer[Unhealthy]
	executing    atomic.Pointer[queuedBlock]
	lastExecuted atomic.Pointer[blocks.Block]
	lastSettled  *atomic.Pointer[blocks.Block]

	headEvents  event.FeedOf[core.ChainHeadEvent]
	chainEvents event.FeedOf[core.ChainEvent]
	logEvents   event.FeedOf[[]*types.Log]
	receipts    *syncMap[common.Hash, eventual.Value[*Receipt]]

	chainContext *chainContext
	chainConfig  *params.ChainConfig
	db           ethdb.Database
	xdb          saetypes.ExecutionResults
	metrics      *metrics
}

// New constructs and starts a new [Executor]. Call [Executor.Close] to stop it.
//
// The post-execution state of the last-executed block MUST be available.
//
// The Executor settles synchronous blocks after executing them and updates
// lastSettled accordingly. lastSettled is not modified for asynchronous blocks.
func New(
	lastExecuted *blocks.Block,
	lastSettled *atomic.Pointer[blocks.Block],
	headerSrc saetypes.HeaderSource,
	chainConfig *params.ChainConfig,
	db ethdb.Database,
	xdb saetypes.ExecutionResults,
	tracker *saedb.Tracker,
	hooks hook.Points,
	logger logging.Logger,
	reg prometheus.Registerer,
) (*Executor, error) {
	m, err := newMetrics(reg, lastExecuted)
	if err != nil {
		return nil, fmt.Errorf("initializing saexec metrics: %w", err)
	}

	e := &Executor{
		Tracker: tracker,
		done:    make(chan struct{}), // closed by [Executor.processQueue] once `queue` is closed and drained
		log:     logger,
		hooks:   hooks,
		// On startup we enqueue every block since the last time the trie DB was
		// committed, so the queue needs sufficient capacity to avoid
		// [Executor.Enqueue] warning about it being too full.
		// queue is closed by [Executor.Close].
		queue: make(chan queuedBlock, 2*tracker.CommitInterval()),
		chainContext: &chainContext{
			headerSrc,
			lru.NewCache[uint64, *types.Header](256), // minimum history for BLOCKHASH op
			logger,
		},
		chainConfig: chainConfig,
		db:          db,
		xdb:         xdb,
		metrics:     m,
		lastSettled: lastSettled,
		receipts:    newSyncMap[common.Hash, eventual.Value[*Receipt]](),
	}
	e.lastExecuted.Store(lastExecuted)

	go e.processQueue() //nolint:errcheck // Stored in [Executor.queueErr] for access via [Executor.HealthCheck]
	return e, nil
}

// Unhealthy is the [error] type returned by [Executor.HealthCheck].
type Unhealthy struct {
	err   error
	cause *blocks.Block
}

// Error implements [error].
func (e *Unhealthy) Error() string {
	return fmt.Sprintf("saexec.Executor unhealthy due to block %d (%#x): %s", e.cause.NumberU64(), e.cause.Hash(), e.err.Error())
}

// Unwrap returns the error that caused the [Executor] to enter an unhealthy
// state.
func (e *Unhealthy) Unwrap() error {
	return e.err
}

// Block returns the block that caused the [Executor] to enter an unhealthy
// state.
func (e *Unhealthy) Block() *blocks.Block {
	return e.cause
}

// queueError returns any error resulting from queue processing, after which
// the [Executor] no longer executes blocks.
func (e *Executor) queueError() error {
	if err := e.queueErr.Load(); err != nil { // Avoids returning typed nil
		return err
	}
	return nil
}

// slowExecutionThreshold is the longest that a block can remain enqueued but
// not yet executed before [Executor.HealthCheck] reports it.
const slowExecutionThreshold = 30 * time.Second

var errSlowExecution = errors.New("slow execution")

// HealthCheck returns any error resulting from queue processing. It MAY return
// nil even if the [Executor] has been closed, as long as the shutdown was
// graceful. This error could indicate a fatal execution error (e.g. invalid
// nonce) or a transitive error (e.g. slow execution). If non-nil, the error
// will be of type [Unhealthy].
func (e *Executor) HealthCheck() error {
	if err := e.queueError(); err != nil {
		return err
	}
	if err := e.slowExecution(time.Now()); err != nil { // Avoids returning typed nil
		return err
	}
	return nil
}

// slowExecution returns a non-nil error i.f.f. the oldest enqueued block was
// enqueued more than [slowExecutionThreshold] before `now` and has not yet
// finished executing.
func (e *Executor) slowExecution(now time.Time) *Unhealthy {
	qb := e.executing.Load()
	if qb == nil {
		return nil
	}
	age := now.Sub(qb.enqueuedAt)
	if age <= slowExecutionThreshold {
		return nil
	}
	return &Unhealthy{
		err:   fmt.Errorf("%w: enqueued %s ago and not yet executed (threshold %s)", errSlowExecution, age, slowExecutionThreshold),
		cause: qb.block,
	}
}

// Close shuts down the [Executor] and waits for all queued blocks to finish
// executing. It returns any error resulting from execution.
func (e *Executor) Close() error {
	close(e.queue)
	<-e.done
	return e.queueError()
}

// ChainConfig returns the config originally passed to [New].
func (e *Executor) ChainConfig() *params.ChainConfig {
	return e.chainConfig
}

// ChainContext returns a context backed by the [blocks.Source] originally
// passed to [New].
func (e *Executor) ChainContext() core.ChainContext {
	return e.chainContext
}

// LastExecuted returns the last-executed block in a threadsafe manner.
func (e *Executor) LastExecuted() *blocks.Block {
	return e.lastExecuted.Load()
}
