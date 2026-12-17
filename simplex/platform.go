// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/validators"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

var _ simplex.PlatformChain = (*PlatformChain)(nil)

// PChainProgressWaiter blocks until the P-chain has progressed.
type PChainProgressWaiter interface {
	// WaitForProgress blocks until either [ctx] is cancelled, or the P-chain
	// height has increased from [height].
	WaitForProgress(ctx context.Context, height uint64) error
}

// PlatformChain exposes the P-chain state of a subnet to Simplex.
type PlatformChain struct {
	subnetID            ids.ID
	state               validators.State
	genesisValidatorSet metadata.NodePKMappings
	progressWaiter      PChainProgressWaiter
}

func newPlatformChain(
	subnetID ids.ID,
	state validators.State,
	genesisValidatorSet metadata.NodePKMappings,
	progressWaiter PChainProgressWaiter,
) *PlatformChain {
	return &PlatformChain{
		subnetID:            subnetID,
		state:               state,
		genesisValidatorSet: genesisValidatorSet,
		progressWaiter:      progressWaiter,
	}
}

// GetMinimumHeight returns the minimum height of the block still in the proposal window.
func (p *PlatformChain) GetMinimumHeight() (uint64, error) {
	return p.state.GetMinimumHeight(context.TODO())
}

// GetCurrentHeight returns the current height of the P-chain.
func (p *PlatformChain) GetCurrentHeight() (uint64, error) {
	return p.state.GetCurrentHeight(context.TODO())
}

// GenesisValidatorSet returns the first ever validator set for this network.
func (p *PlatformChain) GenesisValidatorSet() metadata.NodePKMappings {
	return p.genesisValidatorSet
}

// LastNonSimplexBlockPChainHeight returns the P-chain height of the last non-simplex block in the chain.
func (*PlatformChain) LastNonSimplexBlockPChainHeight() uint64 {
	// TODO: we return zero for now to denote we are starting from simplex consensus.
	// In the future we will support transitioning from snowman -> simplex.
	return 0
}

// GetValidatorSet returns the validators of the subnet at [pChainHeight].
// Validators without a public key are skipped, since they are unable to sign.
func (p *PlatformChain) GetValidatorSet(pChainHeight uint64) (metadata.NodePKMappings, error) {
	vdrs, err := p.state.GetValidatorSet(context.TODO(), pChainHeight, p.subnetID)
	if err != nil {
		return nil, err
	}

	mappings := make(metadata.NodePKMappings, 0, len(vdrs))
	for _, vdr := range vdrs {
		if vdr.PublicKey == nil {
			continue
		}
		mappings = append(mappings, validatorOutputToMapping(vdr))
	}

	return mappings, nil
}

// WaitForProgress blocks until either [ctx] is cancelled, or the P-chain height has increased from [pChainHeight].
func (p *PlatformChain) WaitForProgress(ctx context.Context, pChainHeight uint64) error {
	return p.progressWaiter.WaitForProgress(ctx, pChainHeight)
}

func validatorOutputToMapping(vdr *validators.GetValidatorOutput) metadata.NodePKMapping {
	return metadata.NodePKMapping{
		NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(vdr.NodeID)),
		PubKey: vdr.PublicKey.Compress(),
		Weight: vdr.Weight,
	}
}
