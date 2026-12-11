package simplex

import (
	"context"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/logging"
)

var (
	_ simplex.VM = (*vm)(nil)
)

type vm struct {
	blockBuilder
	log          logging.Logger
	vm           block.ChainVM
	blockTracker *blockTracker
}

func newVM(log logging.Logger, chainVM block.ChainVM) *vm {
	blockTracker := newBlockTracker(chainVM)
	return &vm{
		blockBuilder: newBlockBuilder(log, chainVM, blockTracker),
		log:          log,
		vm:           chainVM,
		blockTracker: blockTracker,
	}
}

func (v *vm) ParseBlock(ctx context.Context, bytes []byte) (common.VMBlock, error) {
	vmblock, err := v.vm.ParseBlock(ctx, bytes)
	if err != nil {
		return nil, err
	}

	return newBlock(vmblock, v.blockTracker), nil
}
