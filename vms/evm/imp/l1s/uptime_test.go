// SPDX-License-Identifier: BUSL-1.1
// Copyright (C) 2026, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package l1s

import (
	"testing"
	"time"

	"github.com/ava-labs/libevm/common/hexutil"
	"github.com/ava-labs/libevm/libevm/options"
	"github.com/ava-labs/libevm/rpc"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/version"
	"github.com/ava-labs/avalanchego/vms/evm/imp/l1s/l1sclient"
)

// withCurrentValidators sets the validator set reported by the P-Chain.
func withCurrentValidators(vdrs map[ids.ID]*validators.GetCurrentValidatorOutput) sutOption {
	return options.Func[sutConfig](func(cfg *sutConfig) {
		cfg.currentValidators = vdrs
	})
}

func TestUptimeRPC(t *testing.T) {
	var (
		validationID = ids.GenerateTestID()
		nodeID       = ids.GenerateTestNodeID()
		start        = time.Unix(1_000_000, 0)
	)
	clockOpt, clock := withVMTime(start)
	ctx, sut := newSUT(t,
		clockOpt,
		withCurrentValidators(map[ids.ID]*validators.GetCurrentValidatorOutput{
			validationID: {
				ValidationID: validationID,
				NodeID:       nodeID,
				Weight:       1,
				StartTime:    uint64(start.Unix()), // #nosec G115 -- start is a hard-coded positive time
				IsActive:     true,
			},
		}),
	)

	// Online for an hour, then offline for an hour, so that the uptime and
	// the time it was computed at differ.
	require.NoErrorf(t, sut.Connected(ctx, nodeID, version.Current), "%T.Connected()", sut.VM)
	clock.Set(start.Add(time.Hour))
	require.NoErrorf(t, sut.Disconnected(ctx, nodeID), "%T.Disconnected()", sut.VM)
	clock.Set(start.Add(2 * time.Hour))

	client := l1sclient.New(sut.EthClient().RPC)
	got, err := client.Uptime(ctx, validationID)
	require.NoErrorf(t, err, "%T.Uptime(%s)", client, validationID)
	want := &l1sclient.Uptime{
		Seconds:     hexutil.Uint64(time.Hour.Seconds()),
		LastUpdated: hexutil.Uint64(start.Add(2 * time.Hour).Unix()), // #nosec G115 -- start is a hard-coded positive time
	}
	require.Equalf(t, want, got, "%T.Uptime(%s)", client, validationID)
}

func TestValidatorAPIDisabled(t *testing.T) {
	ctx, sut := newSUT(t, options.Func[sutConfig](func(c *sutConfig) {
		c.vmConfig.APIs.Remove(apiValidator)
	}))

	client := l1sclient.New(sut.EthClient().RPC)
	validationID := ids.GenerateTestID()
	_, err := client.Uptime(ctx, validationID)
	var rpcErr rpc.Error
	require.ErrorAsf(t, err, &rpcErr, "%T.Uptime(%s)", client, validationID)
	const errCodeMethodNotFound = -32601
	require.Equalf(t, errCodeMethodNotFound, rpcErr.ErrorCode(), "%T.Uptime(%s) error code", client, validationID)
}
