// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sae

import (
	"context"
	"io"
	"math/big"
	"net"
	"testing"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/core/vm"
	"github.com/ava-labs/libevm/libevm/ethapi"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/ava-labs/libevm/params"
	"github.com/ava-labs/libevm/rpc"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/vms/evm/evmclient"
	"github.com/ava-labs/avalanchego/vms/evm/saetest"

	ethereum "github.com/ava-labs/libevm"
)

// A slowClient is an RPC client that can be made to stop reading from its
// connection to the server. See [slowClient.stopReading].
type slowClient struct {
	*evmclient.Client
	// The client reads from the other end of this pipe, into which everything
	// written by the server is copied.
	fromServer *io.PipeWriter
}

// newSlowClient returns a client of the server, connected directly to it
// instead of over a network. The client is closed during test cleanup.
func newSlowClient(ctx context.Context, tb testing.TB, server *rpc.Server) *slowClient {
	tb.Helper()

	// [net.Pipe] is unbuffered so the server can only write if there is a
	// concurrent read from `conn`.
	serverConn, conn := net.Pipe()
	go server.ServeCodec(rpc.NewCodec(serverConn), 0)
	tb.Cleanup(func() {
		// The server closes its end in response.
		require.NoErrorf(tb, conn.Close(), "%T.Close()", conn)
	})

	// Instead of the client reading from `conn`, this goroutine does so on
	// its behalf, until either pipe is closed.
	toClient, fromServer := io.Pipe()
	go func() {
		_, _ = io.Copy(fromServer, conn)
	}()

	client, err := rpc.DialIO(ctx, toClient, conn)
	require.NoError(tb, err, "rpc.DialIO()")
	tb.Cleanup(client.Close)

	return &slowClient{
		Client:     evmclient.New(client),
		fromServer: fromServer,
	}
}

// stopReading results in nothing more being read from the server, blocking
// all of its later writes until they time out.
//
// The server can no longer respond, so the client MUST NOT be used afterwards,
// including to unsubscribe.
func (c *slowClient) stopReading(tb testing.TB) {
	tb.Helper()
	require.NoErrorf(tb, c.fromServer.Close(), "%T.Close()", c.fromServer)
}

// TestSlowSubscriberDoesNotBlockExecution is a regression test for a websocket
// client that stopped reading notifications, which blocked the event feeds
// and therefore block execution.
func TestSlowSubscriberDoesNotBlockExecution(t *testing.T) {
	logger := common.Address{'l', 'o', 'g'}
	ctx, sut := newSUT(t, 1, options.Func[sutConfig](func(c *sutConfig) {
		c.genesis.Alloc[logger] = types.Account{
			Code:    saetest.Ops(vm.PUSH0, vm.PUSH0, vm.LOG0),
			Balance: new(big.Int),
		}
	}))

	slow := newSlowClient(ctx, t, sut.rawVM.rpcProvider.Server())
	_, err := slow.SubscribeNewHead(ctx, make(chan *types.Header))
	require.NoError(t, err, "SubscribeNewHead()")
	_, err = slow.SubscribeFilterLogs(ctx, ethereum.FilterQuery{}, make(chan types.Log))
	require.NoError(t, err, "SubscribeFilterLogs()")
	_, err = slow.EthSubscribe(ctx, make(chan common.Hash), "newPendingTransactions")
	require.NoError(t, err, "EthSubscribe(newPendingTransactions)")
	_, err = slow.EthSubscribe(ctx, make(chan *ethapi.RPCTransaction), "newAcceptedTransactions", true)
	require.NoError(t, err, "EthSubscribe(newAcceptedTransactions, true)")
	slow.stopReading(t)

	const (
		// enough transactions and blocks to fill libevm's buffers
		numBlocks   = 32
		txsPerBlock = 8
	)

	// All other subscriptions should still receive notifications despite the slow subscribers.
	heads := make(chan *types.Header, numBlocks)
	sub, err := sut.SubscribeNewHead(ctx, heads)
	require.NoError(t, err, "SubscribeNewHead()")
	t.Cleanup(sub.Unsubscribe)

	for i := range uint64(numBlocks) {
		// Including transactions from the same account in every block also
		// demonstrates that the mempool is still notified of execution.
		txs := make([]*types.Transaction, txsPerBlock)
		for j := range txs {
			txs[j] = sut.wallet.SetNonceAndSign(t, 0, &types.DynamicFeeTx{
				To:        &logger,
				Gas:       100_000,
				GasFeeCap: big.NewInt(2 * params.GWei),
			})
		}

		b := sut.runConsensusLoop(t, txs...)
		require.Lenf(t, b.Transactions(), txsPerBlock, "transactions in block %d", b.Height())

		require.NoErrorf(t, b.WaitUntilExecuted(ctx), "%T.WaitUntilExecuted() for block %d", b, b.Height())

		received := <-heads
		require.Equalf(t, b.Hash(), received.Hash(), "header %d received by healthy subscriber", i)
	}
}
