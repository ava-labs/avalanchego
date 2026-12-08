package simplex

import (
	"context"
	"time"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	snowCommon "github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/logging"

	"go.uber.org/zap"
)

var (
	_ simplex.VM = (*vm)(nil)
)

type vm struct {
	log          logging.Logger
	vm           block.ChainVM
	blockTracker *blockTracker
}

func newVM(log logging.Logger, chainVM block.ChainVM) *vm {
	return &vm{
		log:          log,
		vm:           chainVM,
		blockTracker: newBlockTracker(chainVM),
	}
}

const (
	maxBackoff  = 5 * time.Second
	initBackoff = 10 * time.Millisecond
)

// BuildBlock continuously tries to build a block until the context is cancelled. If there are no blocks to be built, it will wait for an event from the VM.
// It returns false if the context was cancelled, otherwise it returns the built block and true.
func (v *vm) BuildBlock(ctx context.Context, pChainHeight uint64) (common.VMBlock, error) {
	for curWait := initBackoff; ; curWait = backoff(ctx, curWait) {
		if err := ctx.Err(); err != nil {
			v.log.Debug("Context cancelled, stopping block building", zap.Error(err))
			return nil, err
		}

		err := v.waitForPendingBlock(ctx)
		if err != nil {
			v.log.Debug("Error waiting for incoming block", zap.Error(err))
			continue
		}
		vmBlock, err := v.vm.BuildBlock(ctx)
		if err != nil {
			v.log.Info("Error building block", zap.Error(err))
			continue
		}
		simplexBlock := newBlock(vmBlock, v.blockTracker)
		curWait = initBackoff // Reset backoff after a successful block build
		err = simplexBlock.Verify(ctx, pChainHeight)
		if err != nil {
			v.log.Warn("Error verifying block we built ourselves", zap.Error(err))
			continue
		}

		return simplexBlock, nil
	}
}

// WaitForPendingBlock blocks until a new block is ready to be built from the VM, or until the
// context is cancelled.
func (v *vm) WaitForPendingBlock(ctx context.Context) {
	err := v.waitForPendingBlock(ctx)
	if err != nil {
		v.log.Debug("Error waiting for incoming block", zap.Error(err))
	}
}

func (v *vm) waitForPendingBlock(ctx context.Context) error {
	for curBackoff := initBackoff; ; curBackoff = backoff(ctx, curBackoff) {
		msg, err := v.vm.WaitForEvent(ctx)
		if err != nil {
			return err
		}
		if msg == snowCommon.PendingTxs {
			return nil
		}
		v.log.Warn("Received unexpected message", zap.Stringer("message", msg))
	}
}

// backoff waits for `backoff` duration before returning the next backoff duration.
// It doubles the backoff duration each time it is called, up to a maximum of `maxBackoff`.
func backoff(ctx context.Context, backoff time.Duration) time.Duration {
	select {
	case <-ctx.Done():
		return 0
	case <-time.After(backoff):
	}

	return min(maxBackoff, 2*backoff) // exponential backoff
}

func (v *vm) ParseBlock(ctx context.Context, bytes []byte) (common.VMBlock, error) {
	vmblock, err := v.parser.ParseBlock(ctx, bytes)
	if err != nil {
		return nil, err
	}

	return newBlock(vmblock, v.blockTracker), nil
}
