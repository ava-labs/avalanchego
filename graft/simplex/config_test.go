// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/simplex"
	"github.com/ava-labs/avalanchego/ids"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
)

func TestParameterConfigVerify(t *testing.T) {
	validValidators := []metadata.NodeBLSMapping{{}}

	tests := []struct {
		name          string
		params        ParameterConfig
		expectedError error
	}{
		{
			name: "valid",
			params: ParameterConfig{
				MaxNetworkDelay:   time.Second,
				InitialValidators: validValidators,
			},
		},
		{
			name: "zero values select defaults",
			params: ParameterConfig{
				InitialValidators: validValidators,
			},
		},
		{
			name: "negative MaxNetworkDelay",
			params: ParameterConfig{
				MaxNetworkDelay:   -time.Second,
				InitialValidators: validValidators,
			},
			expectedError: ErrInvalidParameters,
		},
		{
			name: "empty InitialValidators",
			params: ParameterConfig{
				MaxNetworkDelay:   time.Second,
				InitialValidators: []metadata.NodeBLSMapping{},
			},
			expectedError: ErrInvalidParameters,
		},
		{
			name: "nil InitialValidators",
			params: ParameterConfig{
				MaxNetworkDelay: time.Second,
			},
			expectedError: ErrInvalidParameters,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.params.Verify()
			require.ErrorIs(t, err, test.expectedError)
		})
	}
}

func TestMaybeAssignDefaultConfig(t *testing.T) {
	tests := []struct {
		name     string
		input    ParameterConfig
		expected ParameterConfig
	}{
		{
			name:  "all zero fields filled from defaults",
			input: ParameterConfig{},
			expected: ParameterConfig{
				MaxNetworkDelay:      DefaultMaxNetworkDelay,
				MaxRoundWindow:       simplex.DefaultMaxRoundWindow,
				MaxBlacklistedRounds: simplex.DefaultMaxBlacklistedRounds,
				WALGCInterval:        DefaultWALGCInterval,
			},
		},
		{
			name: "all non-zero fields preserved",
			input: ParameterConfig{
				WALMaxSizeBytes:      1024,
				MaxNetworkDelay:      DefaultMaxNetworkDelay + time.Second,
				MaxRoundWindow:       simplex.DefaultMaxRoundWindow + 1,
				MaxBlacklistedRounds: simplex.DefaultMaxBlacklistedRounds + 1,
				WALGCInterval:        DefaultWALGCInterval + 1,
			},
			expected: ParameterConfig{
				WALMaxSizeBytes:      1024,
				MaxNetworkDelay:      DefaultMaxNetworkDelay + time.Second,
				MaxRoundWindow:       simplex.DefaultMaxRoundWindow + 1,
				MaxBlacklistedRounds: simplex.DefaultMaxBlacklistedRounds + 1,
				WALGCInterval:        DefaultWALGCInterval + 1,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := Config{ParameterConfig: test.input}
			maybeAssignDefaultConfig(&config)
			require.Equal(t, test.expected, config.ParameterConfig)
		})
	}
}

func TestParameterConfigJSON(t *testing.T) {
	require := require.New(t)

	shortNodeID := ids.GenerateTestNodeID()
	longNodeID := common.NodeID{LongID: ids.GenerateTestID()}

	params := ParameterConfig{
		InitialValidators: []metadata.NodeBLSMapping{
			{
				NodeID: metadata.NewEncodedNodeID(common.NodeIDFromAvalancheID(shortNodeID)),
				BLSKey: []byte{0x01, 0x02},
				Weight: 1,
			},
			{
				NodeID: metadata.NewEncodedNodeID(longNodeID),
				BLSKey: []byte{0x03},
				Weight: 2,
			},
		},
		WALMaxSizeBytes:      1024,
		MaxNetworkDelay:      time.Second,
		MaxRoundWindow:       10,
		WALGCInterval:        100,
		MaxBlacklistedRounds: 5,
	}

	bytes, err := json.Marshal(params)
	require.NoError(err)

	// Node IDs are encoded as strings, and an empty LongID is omitted.
	var raw struct {
		InitialValidators []struct {
			NodeID map[string]string `json:"nodeID"`
		} `json:"initialValidators"`
	}
	require.NoError(json.Unmarshal(bytes, &raw))
	require.Equal(
		map[string]string{"shortID": ids.ShortID(shortNodeID).String()},
		raw.InitialValidators[0].NodeID,
	)
	require.Equal(
		map[string]string{
			"shortID": ids.ShortEmpty.String(),
			"longID":  ids.ID(longNodeID.LongID).String(),
		},
		raw.InitialValidators[1].NodeID,
	)

	var parsed ParameterConfig
	require.NoError(json.Unmarshal(bytes, &parsed))
	require.Equal(params, parsed)
}
