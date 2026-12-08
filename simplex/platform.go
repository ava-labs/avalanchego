package simplex

import (
	"context"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/validators"
)

var _ simplex.PlatformChain = (*PlatformChain)(nil)

type PChainProgressWaiter interface {
	WaitForProgress(ctx context.Context, height uint64) error
}

type PlatformChain struct {
	subnetID            ids.ID
	state               validators.State
	genesisValidatorSet metadata.NodeBLSMappings
	progressWaiter      PChainProgressWaiter
}

func newPlatformChain(subnetID ids.ID, state validators.State, genesisValidatorSet metadata.NodeBLSMappings, progressWaiter PChainProgressWaiter) *PlatformChain {
	p := &PlatformChain{
		subnetID:            subnetID,
		state:               state,
		genesisValidatorSet: genesisValidatorSet,
		progressWaiter:      progressWaiter,
	}
	return p
}

func (p *PlatformChain) GetMinimumHeight(ctx context.Context) (uint64, error) {
	return p.state.GetMinimumHeight(ctx)
}

func (p *PlatformChain) GetCurrentHeight(ctx context.Context) (uint64, error) {
	return p.state.GetCurrentHeight(ctx)
}

func (p *PlatformChain) GenesisValidatorSet() metadata.NodeBLSMappings {
	return p.genesisValidatorSet
}

func (p *PlatformChain) LastNonSimplexBlockPChainHeight() uint64 {
	return 0 // TODO: we set the zero for now to denote we are starting from simplex consensus. In the future we will support transitioning from snowman -> simplex.
}

func (p *PlatformChain) GetValidatorSet(pChainHeight uint64) (metadata.NodeBLSMappings, error) {
	vdrs, err := p.state.GetValidatorSet(context.TODO(), pChainHeight, p.subnetID)
	if err != nil {
		return nil, err
	}

	mappings := make([]metadata.NodeBLSMapping, 0, len(vdrs))
	for _, vldr := range vdrs {
		mappings = append(mappings, validatorOutputToMapping(vldr))
	}

	return mappings, nil
}

func validatorOutputToMapping(vldr *validators.GetValidatorOutput) metadata.NodeBLSMapping {
	return metadata.NodeBLSMapping{
		NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(vldr.NodeID)),
		BLSKey: vldr.PublicKey.Compress(),
		Weight: vldr.Weight,
	}
}

func (p *PlatformChain) WaitForProgress(ctx context.Context, pChainHeight uint64) error {
	return p.progressWaiter.WaitForProgress(ctx, pChainHeight)
}
