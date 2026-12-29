// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package handler

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/network/wire"
)

func TestEngineManager_Get(t *testing.T) {
	type args struct {
		engineType wire.EngineType
	}

	dag := &Engine{}
	chain := &Engine{}

	type expected struct {
		engine *Engine
	}

	tests := []struct {
		name     string
		args     args
		expected expected
	}{
		{
			name: "request unspecified engine",
			args: args{
				engineType: wire.EngineTypeUnspecified,
			},
			expected: expected{
				engine: nil,
			},
		},
		{
			name: "request dag engine",
			args: args{
				engineType: wire.EngineTypeDAG,
			},
			expected: expected{
				engine: dag,
			},
		},
		{
			name: "request chain engine",
			args: args{
				engineType: wire.EngineTypeChain,
			},
			expected: expected{
				engine: chain,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := EngineManager{
				DAG:   dag,
				Chain: chain,
			}

			require.Equal(t, test.expected.engine, e.Get(test.args.engineType))
		})
	}
}
