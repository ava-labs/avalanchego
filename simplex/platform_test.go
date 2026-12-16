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
	const pChainHeight = uint64(42)

	sk0, err := localsigner.New()
	require.NoError(t, err)
	sk1, err := localsigner.New()
	require.NoError(t, err)

	var (
		subnetID    = ids.GenerateTestID()
		nodeID0     = ids.GenerateTestNodeID()
		nodeID1     = ids.GenerateTestNodeID()
		noKeyNodeID = ids.GenerateTestNodeID()

		vdr0 = &validators.GetValidatorOutput{NodeID: nodeID0, PublicKey: sk0.PublicKey(), Weight: 1}
		vdr1 = &validators.GetValidatorOutput{NodeID: nodeID1, PublicKey: sk1.PublicKey(), Weight: 2}

		mapping0 = metadata.NodePKMapping{
			NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(nodeID0)),
			PubKey: sk0.PublicKey().Compress(),
			Weight: 1,
		}
		mapping1 = metadata.NodePKMapping{
			NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(nodeID1)),
			PubKey: sk1.PublicKey().Compress(),
			Weight: 2,
		}
	)

	tests := []struct {
		name     string
		vdrs     map[ids.NodeID]*validators.GetValidatorOutput
		err      error
		expected metadata.NodePKMappings
	}{
		{
			name: "success",
			vdrs: map[ids.NodeID]*validators.GetValidatorOutput{
				nodeID0: vdr0,
				nodeID1: vdr1,
			},
			expected: metadata.NodePKMappings{mapping0, mapping1},
		},
		{
			name: "skips validators without a public key",
			vdrs: map[ids.NodeID]*validators.GetValidatorOutput{
				nodeID0:     vdr0,
				noKeyNodeID: {NodeID: noKeyNodeID, Weight: 100},
			},
			expected: metadata.NodePKMappings{mapping0},
		},
		{
			name: "error",
			err:  errTestPlatform,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			state := &validatorstest.State{
				T: t,
				GetValidatorSetF: func(_ context.Context, height uint64, gotSubnetID ids.ID) (map[ids.NodeID]*validators.GetValidatorOutput, error) {
					require.Equal(pChainHeight, height)
					require.Equal(subnetID, gotSubnetID)
					return tt.vdrs, tt.err
				},
			}
			p := newPlatformChain(subnetID, state, nil, &testProgressWaiter{})

			mappings, err := p.GetValidatorSet(pChainHeight)
			require.ErrorIs(err, tt.err)
			// The order of the returned validators is unspecified.
			require.ElementsMatch(tt.expected, mappings)
		})
	}
}

func TestPlatformChainWaitForProgress(t *testing.T) {
	require := require.New(t)

	waiter := &testProgressWaiter{err: errTestPlatform}
	p := newPlatformChain(ids.GenerateTestID(), &validatorstest.State{T: t}, nil, waiter)

	err := p.WaitForProgress(t.Context(), 9)
	require.ErrorIs(err, errTestPlatform)
	require.Equal(uint64(9), waiter.height)
}
