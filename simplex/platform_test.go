// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/snow/validators/validatorstest"
	"github.com/ava-labs/avalanchego/utils/crypto/bls/signer/localsigner"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

var errTestPlatform = errors.New("platform test error")

type testProgressWaiter struct {
	height uint64
	err    error
}

func (w *testProgressWaiter) WaitForProgress(_ context.Context, height uint64) error {
	w.height = height
	return w.err
}

func TestPlatformChainHeights(t *testing.T) {
	tests := []struct {
		name          string
		minimumHeight uint64
		currentHeight uint64
		err           error
	}{
		{name: "success", minimumHeight: 7, currentHeight: 9},
		{name: "error", err: errTestPlatform},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			state := &validatorstest.State{
				T: t,
				GetMinimumHeightF: func(context.Context) (uint64, error) {
					return tt.minimumHeight, tt.err
				},
				GetCurrentHeightF: func(context.Context) (uint64, error) {
					return tt.currentHeight, tt.err
				},
			}
			p := newPlatformChain(ids.GenerateTestID(), state, nil, &testProgressWaiter{})

			minimumHeight, err := p.GetMinimumHeight()
			require.ErrorIs(err, tt.err)
			require.Equal(tt.minimumHeight, minimumHeight)

			currentHeight, err := p.GetCurrentHeight()
			require.ErrorIs(err, tt.err)
			require.Equal(tt.currentHeight, currentHeight)
		})
	}
}

func TestPlatformChainGenesis(t *testing.T) {
	require := require.New(t)

	genesis := metadata.NodePKMappings{
		{
			NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(ids.GenerateTestNodeID())),
			PubKey: []byte{1, 2, 3},
			Weight: 5,
		},
	}
	p := newPlatformChain(ids.GenerateTestID(), &validatorstest.State{T: t}, genesis, &testProgressWaiter{})

	require.Equal(genesis, p.GenesisValidatorSet())
}

func TestPlatformChainGetValidatorSet(t *testing.T) {
	require := require.New(t)

	const (
		numValidators = 10
		pChainHeight  = uint64(42)
	)
	subnetID := ids.GenerateTestID()

	vdrs := make(map[ids.NodeID]*validators.GetValidatorOutput, numValidators)
	for i := range numValidators {
		sk, err := localsigner.New()
		require.NoError(err)

		nodeID := ids.GenerateTestNodeID()
		vdrs[nodeID] = &validators.GetValidatorOutput{
			NodeID:    nodeID,
			PublicKey: sk.PublicKey(),
			Weight:    uint64(i + 1),
		}
	}
	state := &validatorstest.State{
		T: t,
		GetValidatorSetF: func(_ context.Context, height uint64, gotSubnetID ids.ID) (map[ids.NodeID]*validators.GetValidatorOutput, error) {
			require.Equal(pChainHeight, height)
			require.Equal(subnetID, gotSubnetID)
			return vdrs, nil
		},
	}
	p := newPlatformChain(subnetID, state, nil, &testProgressWaiter{})

	mappings, err := p.GetValidatorSet(pChainHeight)
	require.NoError(err)
	require.Len(mappings, len(vdrs))

	for _, mapping := range mappings {
		nodeID, err := mapping.NodeID.ToNodeID().ToAvalancheID()
		require.NoError(err)

		vdr, ok := vdrs[nodeID]
		require.True(ok)
		require.Equal(vdr.Weight, mapping.Weight)
		require.Equal(vdr.PublicKey.Compress(), mapping.PubKey)
	}
}

// TestPlatformChainGetValidatorSetSkipsMissingPublicKey ensures validators without a public key are left out.
func TestPlatformChainGetValidatorSetSkipsMissingPublicKey(t *testing.T) {
	require := require.New(t)

	sk, err := localsigner.New()
	require.NoError(err)

	var (
		nodeID      = ids.GenerateTestNodeID()
		noKeyNodeID = ids.GenerateTestNodeID()
	)
	state := &validatorstest.State{
		T: t,
		GetValidatorSetF: func(context.Context, uint64, ids.ID) (map[ids.NodeID]*validators.GetValidatorOutput, error) {
			return map[ids.NodeID]*validators.GetValidatorOutput{
				nodeID:      {NodeID: nodeID, PublicKey: sk.PublicKey(), Weight: 1},
				noKeyNodeID: {NodeID: noKeyNodeID, Weight: 100},
			}, nil
		},
	}
	p := newPlatformChain(ids.GenerateTestID(), state, nil, &testProgressWaiter{})

	mappings, err := p.GetValidatorSet(0)
	require.NoError(err)
	require.Equal(metadata.NodePKMappings{
		{
			NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(nodeID)),
			PubKey: sk.PublicKey().Compress(),
			Weight: 1,
		},
	}, mappings)
}

func TestPlatformChainGetValidatorSetError(t *testing.T) {
	require := require.New(t)

	state := &validatorstest.State{
		T: t,
		GetValidatorSetF: func(context.Context, uint64, ids.ID) (map[ids.NodeID]*validators.GetValidatorOutput, error) {
			return nil, errTestPlatform
		},
	}
	p := newPlatformChain(ids.GenerateTestID(), state, nil, &testProgressWaiter{})

	_, err := p.GetValidatorSet(0)
	require.ErrorIs(err, errTestPlatform)
}

func TestPlatformChainWaitForProgress(t *testing.T) {
	require := require.New(t)

	waiter := &testProgressWaiter{err: errTestPlatform}
	p := newPlatformChain(ids.GenerateTestID(), &validatorstest.State{T: t}, nil, waiter)

	err := p.WaitForProgress(t.Context(), 9)
	require.ErrorIs(err, errTestPlatform)
	require.Equal(uint64(9), waiter.height)
}
