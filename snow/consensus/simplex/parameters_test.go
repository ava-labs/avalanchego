// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex"
)

func TestParametersVerify(t *testing.T) {
	validValidators := []ValidatorInfo{{}}

	tests := []struct {
		name          string
		params        Parameters
		expectedError error
	}{
		{
			name: "valid",
			params: Parameters{
				ParameterConfig: simplex.ParameterConfig{
					MaxNetworkDelay: time.Second,
				},
				InitialValidators: validValidators,
			},
			expectedError: nil,
		},
		{
			name: "invalid ParameterConfig",
			params: Parameters{
				ParameterConfig: simplex.ParameterConfig{
					MaxNetworkDelay: -time.Second,
				},
				InitialValidators: validValidators,
			},
			expectedError: simplex.ErrInvalidParameters,
		},
		{
			name: "empty InitialValidators",
			params: Parameters{
				InitialValidators: []ValidatorInfo{},
			},
			expectedError: ErrInvalidParameters,
		},
		{
			name: "nil InitialValidators",
			params: Parameters{
				InitialValidators: nil,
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
