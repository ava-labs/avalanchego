// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman/snowmantest"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/utils/logging"
)

// newTestBlockBuilder returns a blockBuilder backed by [vm] whose block tracker
// has the genesis block as its latest block.
func newTestBlockBuilder(vm *wrappedVM) *blockBuilder {
	bt := newBlockTracker(vm)

	bb := newBlockBuilder(logging.NoLog{}, vm, bt)
	return &bb
}

func TestBlockBuilder(t *testing.T) {
	child := snowmantest.BuildChild(snowmantest.Genesis)

	tests := []struct {
		name          string
		vmBlockBuildF func(ctx context.Context) (snowman.Block, error)
		expectedErr   error
	}{
		{
			name: "build block successfully",
			vmBlockBuildF: func(context.Context) (snowman.Block, error) {
				return child, nil
			},
		},
		{
			name: "fail to build block",
			vmBlockBuildF: func(context.Context) (snowman.Block, error) {
				return nil, errors.New("failed to build block")
			},
			expectedErr: context.DeadlineExceeded,
		},
		{
			name: "fail to verify block",
			vmBlockBuildF: func(context.Context) (snowman.Block, error) {
				b := snowmantest.BuildChild(snowmantest.Genesis)
				b.VerifyV = errors.New("verification failed")
				return b, nil
			},
			expectedErr: context.DeadlineExceeded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count := 0
			vm := newTestVM()
			vm.WaitForEventF = func(context.Context) (common.Message, error) {
				count++
				return common.PendingTxs, nil
			}
			vm.BuildBlockF = tt.vmBlockBuildF

			bb := newTestBlockBuilder(vm)

			timeoutCtx, cancelCtx := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancelCtx()

			block, err := bb.BuildBlock(timeoutCtx, 0, [32]byte(snowmantest.GenesisID))
			require.ErrorIs(t, err, tt.expectedErr)
			if tt.expectedErr != nil {
				require.Nil(t, block)
				require.Greater(t, count, 1)
				return
			}
			require.Equal(t, [32]byte(child.ID()), block.Digest())
		})
	}
}

// TestBlockBuilderUnexpectedParent tests that a block is discarded if the VM's
// preference changed before it was built, and that it is rebuilt on the requested parent.
func TestBlockBuilderUnexpectedParent(t *testing.T) {
	timedOut := snowmantest.BuildChild(snowmantest.Genesis)
	wrongParent := snowmantest.BuildChild(timedOut)
	child := snowmantest.BuildChild(snowmantest.Genesis)

	vm := newTestVM()
	preferred := timedOut.ID()
	vm.SetPreferenceF = func(_ context.Context, id ids.ID) error {
		preferred = id
		return nil
	}
	vm.WaitForEventF = func(context.Context) (common.Message, error) {
		// The preference must be set before every attempt.
		require.Equal(t, snowmantest.GenesisID, preferred)
		return common.PendingTxs, nil
	}

	// The preference moves to [timedOut] before the first build.
	toBuild := []*snowmantest.Block{wrongParent, child}
	vm.BuildBlockF = func(context.Context) (snowman.Block, error) {
		built := toBuild[0]
		toBuild = toBuild[1:]
		preferred = built.Parent()
		return built, nil
	}

	bb := newTestBlockBuilder(vm)
	block, err := bb.BuildBlock(t.Context(), 0, [32]byte(snowmantest.GenesisID))
	require.NoError(t, err)
	require.Equal(t, [32]byte(child.ID()), block.Digest())

	_, tracked := bb.blockTracker.tree.Get(wrongParent)
	require.False(t, tracked)
}

func TestBlockBuilderCancelContext(t *testing.T) {
	vm := newTestVM()
	vm.WaitForEventF = func(ctx context.Context) (common.Message, error) {
		<-ctx.Done()
		return 0, ctx.Err()
	}

	bb := newTestBlockBuilder(vm)

	timeoutCtx, cancelCtx := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancelCtx()

	block, err := bb.BuildBlock(timeoutCtx, 0, [32]byte(snowmantest.GenesisID))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, block)
}

func TestWaitForPendingBlock(t *testing.T) {
	vm := newTestVM()
	count := 0
	vm.WaitForEventF = func(context.Context) (common.Message, error) {
		if count == 0 {
			count++
			return common.StateSyncDone, nil
		}
		return common.PendingTxs, nil
	}

	bb := newTestBlockBuilder(vm)

	bb.WaitForPendingBlock(t.Context())
	require.Equal(t, 1, count)
}

func TestBlockBuildingExponentialBackoff(t *testing.T) {
	const (
		failedAttempts       = 7
		minimumExpectedDelay = initBackoff * (1<<failedAttempts - 1)
	)

	child := snowmantest.BuildChild(snowmantest.Genesis)
	vm := newTestVM()
	vm.WaitForEventF = func(context.Context) (common.Message, error) {
		return common.PendingTxs, nil
	}

	count := 0
	vm.BuildBlockF = func(context.Context) (snowman.Block, error) {
		if count < failedAttempts {
			count++
			return nil, errors.New("failed to build block")
		}

		// on the 8th try, return the block successfully
		return child, nil
	}

	bb := newTestBlockBuilder(vm)

	start := time.Now()
	block, err := bb.BuildBlock(t.Context(), 0, [32]byte(snowmantest.GenesisID))
	endTime := time.Since(start)

	require.NoError(t, err)
	require.Equal(t, [32]byte(child.ID()), block.Digest())

	// 10, 20, 40, 80, 160, 320, 640 = 1270ms
	require.GreaterOrEqual(t, endTime, minimumExpectedDelay)
}

func TestWaitForPendingBlockBackoff(t *testing.T) {
	const (
		failedAttempts       = 7
		minimumExpectedDelay = initBackoff * (1<<failedAttempts - 1)
	)

	vm := newTestVM()
	count := 0
	vm.WaitForEventF = func(context.Context) (common.Message, error) {
		if count < failedAttempts {
			count++
			return common.StateSyncDone, nil
		}

		return common.PendingTxs, nil
	}

	bb := newBlockBuilder(logging.NoLog{}, vm, nil)

	start := time.Now()
	bb.WaitForPendingBlock(t.Context())
	endTime := time.Since(start)

	// 10, 20, 40, 80, 160, 320, 640 = 1270ms
	require.GreaterOrEqual(t, endTime, minimumExpectedDelay)
}
