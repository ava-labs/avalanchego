// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package subnets

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/consensus/snowball"
	"github.com/ava-labs/avalanchego/utils/set"
)

var validParameters = snowball.Parameters{
	K:                     1,
	AlphaPreference:       1,
	AlphaConfidence:       1,
	Beta:                  1,
	ConcurrentRepolls:     1,
	OptimalProcessing:     1,
	MaxOutstandingItems:   1,
	MaxItemProcessingTime: 1,
}

func TestValidParameters(t *testing.T) {
	tests := []struct {
		name        string
		s           Config
		expectedErr error
	}{
		{
			name: "invalid snow consensus parameters",
			s: Config{
				SnowParameters: &snowball.Parameters{
					K:               2,
					AlphaPreference: 1,
				},
			},
			expectedErr: snowball.ErrParametersInvalid,
		},
		{
			name: "invalid allowed node IDs",
			s: Config{
				AllowedNodes:   set.Of(ids.GenerateTestNodeID()),
				ValidatorOnly:  false,
				SnowParameters: &validParameters,
			},
			expectedErr: errAllowedNodesWhenNotValidatorOnly,
		},
		{
			name: "valid snowball parameters",
			s: Config{
				SnowParameters: &validParameters,
				ValidatorOnly:  false,
			},
			expectedErr: nil,
		},
		{
			name: "valid simplex parameters",
			s: Config{
				SimplexParameters: &simplex.ParameterConfig{
					MaxNetworkDelay: 1 * time.Second,
					InitialValidators: []metadata.NodeBLSMapping{{
						NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(ids.GenerateTestNodeID())),
						BLSKey: []byte{0x01},
						Weight: 1,
					}},
				},
				ValidatorOnly: false,
			},
			expectedErr: nil,
		},
		{
			name:        "no consensus parameters",
			s:           Config{},
			expectedErr: errNoParametersSet,
		},
		{
			name: "invalid simplex parameters",
			s: Config{
				SimplexParameters: &simplex.ParameterConfig{
					MaxNetworkDelay: -1,
				},
			},
			expectedErr: simplex.ErrInvalidParameters,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.s.ValidParameters()
			require.ErrorIs(t, err, tt.expectedErr)
		})
	}
}

// TestValidConsensusConfiguration tests the three meaningful states of
// ValidConsensusConfiguration: zero, one, or more than one consensus parameter
// set.
func TestValidConsensusConfiguration(t *testing.T) {
	tests := []struct {
		name    string
		config  Config
		wantErr error
	}{
		{
			name:   "none set",
			config: Config{},
		},
		{
			name:   "one set",
			config: Config{SimplexParameters: &simplex.ParameterConfig{}},
		},
		{
			name:    "two set",
			config:  Config{SimplexParameters: &simplex.ParameterConfig{}, SnowParameters: &snowball.Parameters{}},
			wantErr: ErrTooManyConsensusParameters,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.config.ValidConsensusConfiguration()
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}
