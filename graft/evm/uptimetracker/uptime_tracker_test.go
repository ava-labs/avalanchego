// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package uptimetracker

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/database/memdb"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/snow/validators/validatorstest"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/logging/loggingtest"
	"github.com/ava-labs/avalanchego/utils/timer/mockable"
)

type testStep struct {
	timestamp              time.Time
	validators             []validators.GetCurrentValidatorOutput
	connectedValidators    []ids.NodeID
	disconnectedValidators []ids.NodeID
}

func TestUptimeTracker_GetUptime(t *testing.T) {
	startTime := time.Unix(1_000_000, 0)

	tests := []struct {
		name  string
		steps []testStep

		validationID ids.ID

		wantUptime      time.Duration
		wantLastUpdated time.Time
		wantErr         error
	}{
		{
			name:    "no validators",
			wantErr: ErrValidationIDNotFound,
		},
		{
			name: "one validator",
			steps: []testStep{
				{
					timestamp: startTime.Add(10 * time.Second),
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{2},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      10 * time.Second,
			wantLastUpdated: startTime.Add(10 * time.Second),
		},
		{
			name: "one validator added and removed",
			steps: []testStep{
				{
					timestamp: startTime.Add(10 * time.Second),
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{2},
							StartTime:    10,
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(20 * time.Second),
				},
			},
			validationID: ids.ID{1},
			wantErr:      ErrValidationIDNotFound,
		},
		{
			name: "one validator deactivated",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     false,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      10 * time.Second,
			wantLastUpdated: startTime.Add(10 * time.Second),
		},
		{
			name: "one validator deactivated and reactivated",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     false,
						},
					},
				},
				{
					timestamp: startTime.Add(20 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      10 * time.Second,
			wantLastUpdated: startTime.Add(20 * time.Second),
		},
		{
			name: "one validator disconnected",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					disconnectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      10 * time.Second,
			wantLastUpdated: startTime.Add(10 * time.Second),
		},
		{
			name: "one validator connected and disconnected",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					disconnectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(20 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      10 * time.Second,
			wantLastUpdated: startTime.Add(20 * time.Second),
		},
		{
			name: "validator never connected",
			steps: []testStep{
				{
					timestamp: startTime,
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantLastUpdated: startTime,
		},
		{
			name: "validator removed",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{},
					},
				},
			},
			validationID: ids.ID{1},
			wantErr:      ErrValidationIDNotFound,
		},
		{
			name: "connected inactive validator becomes active",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantLastUpdated: startTime.Add(10 * time.Second),
		},
		{
			name: "disconnected inactive validator becomes connected + active",
			steps: []testStep{
				{
					timestamp: startTime,
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantLastUpdated: startTime.Add(10 * time.Second),
		},
		{
			name: "deactivated validator leaves validator set",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
				},
			},
			validationID: ids.ID{1},
			wantErr:      ErrValidationIDNotFound,
		},
		{
			name: "validator has no updates",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(20 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      20 * time.Second,
			wantLastUpdated: startTime.Add(20 * time.Second),
		},
		{
			name: "connected validator rejoins validator set",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
				},
				{
					timestamp: startTime.Add(20 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Add(10 * time.Second).Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      10 * time.Second,
			wantLastUpdated: startTime.Add(20 * time.Second),
		},
		{
			name: "disconnected validator reactivated",
			steps: []testStep{
				{
					timestamp: startTime,
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     false,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(80 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{1},
			wantUptime:      0, // never connected
			wantLastUpdated: startTime.Add(80 * time.Second),
		},
		{
			name: "connected node re-registered as inactive validator",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     false,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
				},
				{
					timestamp: startTime.Add(30 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{2},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Add(20 * time.Second).Unix()),
							IsActive:     false,
						},
					},
				},
			},
			validationID:    ids.ID{2},
			wantUptime:      0,
			wantLastUpdated: startTime.Add(30 * time.Second),
		},
		{
			name: "connected inactive validator re-registered as active",
			steps: []testStep{
				{
					timestamp: startTime,
					connectedValidators: []ids.NodeID{
						{1},
					},
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{1},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     false,
						},
					},
				},
				{
					timestamp: startTime,
					// The inactive validator is removed.
				},
				{
					timestamp: startTime,
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{2},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
				{
					timestamp: startTime.Add(10 * time.Second),
					validators: []validators.GetCurrentValidatorOutput{
						{
							ValidationID: ids.ID{2},
							NodeID:       ids.NodeID{1},
							StartTime:    uint64(startTime.Unix()),
							IsActive:     true,
						},
					},
				},
			},
			validationID:    ids.ID{2},
			wantUptime:      10 * time.Second,
			wantLastUpdated: startTime.Add(10 * time.Second),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require := require.New(t)

			validatorState := &validatorstest.State{}
			subnetID := ids.GenerateTestID()
			db := memdb.New()
			clock := &mockable.Clock{}

			uptimeTracker, err := New(validatorState, subnetID, db, clock)
			require.NoError(err)

			pChainHeight := uint64(0)
			for _, step := range tt.steps {
				clock.Set(step.timestamp)

				for _, v := range step.connectedValidators {
					require.NoError(uptimeTracker.Connect(v))
				}

				for _, v := range step.disconnectedValidators {
					require.NoError(uptimeTracker.Disconnect(v))
				}

				validatorState.GetCurrentValidatorSetF = func(
					context.Context,
					ids.ID,
				) (
					map[ids.ID]*validators.GetCurrentValidatorOutput,
					uint64,
					error,
				) {
					validatorsMap := make(map[ids.ID]*validators.GetCurrentValidatorOutput)

					for _, v := range step.validators {
						validatorsMap[v.ValidationID] = &v
					}

					pChainHeight += 1
					return validatorsMap, pChainHeight, nil
				}

				require.NoError(uptimeTracker.Sync(t.Context()))
			}

			gotUptime, gotLastUpdated, err := uptimeTracker.GetUptime(
				tt.validationID,
			)

			require.ErrorIs(err, tt.wantErr)
			require.Equal(tt.wantLastUpdated, gotLastUpdated)
			require.Equal(tt.wantUptime, gotUptime)
			require.NoError(uptimeTracker.Shutdown())
		})
	}
}

// TestUptimeTracker_Restart ensures that uptime is preserved across a restart,
// based on whether the validator was active or not.
func TestUptimeTracker_Restart(t *testing.T) {
	start := time.Unix(0, 0)
	shutdown := start.Add(10 * time.Second)
	restart := start.Add(time.Hour)
	end := restart.Add(10 * time.Second)

	tests := []struct {
		name       string
		isActive   bool
		wantUptime time.Duration
	}{
		{
			name:       "active_validator",
			isActive:   true,
			wantUptime: end.Sub(start),
		},
		{
			name:     "inactive_validator",
			isActive: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var (
				validationID = ids.GenerateTestID()
				nodeID       = ids.GenerateTestNodeID()
				subnetID     = ids.GenerateTestID()
			)

			db := memdb.New()
			clock := &mockable.Clock{}
			clock.Set(start)
			validatorState := &validatorstest.State{
				GetCurrentValidatorSetF: func(context.Context, ids.ID) (map[ids.ID]*validators.GetCurrentValidatorOutput, uint64, error) {
					return map[ids.ID]*validators.GetCurrentValidatorOutput{
						validationID: {
							ValidationID: validationID,
							StartTime:    uint64(start.Unix()),
							NodeID:       nodeID,
							IsActive:     tt.isActive,
						},
					}, 0, nil
				},
			}
			uptimeTracker, err := New(validatorState, subnetID, db, clock)
			require.NoError(t, err, "New()")
			require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)
			require.NoErrorf(t, uptimeTracker.Connect(nodeID), "%T.Connect(%s)", uptimeTracker, nodeID)

			clock.Set(shutdown)
			require.NoErrorf(t, uptimeTracker.Shutdown(), "%T.Shutdown()", uptimeTracker)

			t.Run("restart", func(t *testing.T) {
				clock.Set(restart)
				uptimeTracker, err = New(validatorState, subnetID, db, clock)
				require.NoError(t, err, "New()")
				require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)
				require.NoErrorf(t, uptimeTracker.Connect(nodeID), "%T.Connect(%s)", uptimeTracker, nodeID)

				clock.Set(end)
				uptime, lastUpdated, err := uptimeTracker.GetUptime(validationID)
				require.NoErrorf(t, err, "%T.GetUptime()", uptimeTracker)
				require.Equalf(t, tt.wantUptime, uptime, "%T.GetUptime() uptime", uptimeTracker)
				require.Equalf(t, end, lastUpdated, "%T.GetUptime() lastUpdated", uptimeTracker)
				require.NoErrorf(t, uptimeTracker.Shutdown(), "%T.Shutdown()", uptimeTracker)
			})
		})
	}
}

// TestUptimeTracker_ActivatedBeforeCrash ensures that a validator observed
// as inactive is not credited for that time if the tracker restarts without
// shutting down.
func TestUptimeTracker_ActivatedBeforeCrash(t *testing.T) {
	var (
		start      = time.Unix(0, 0)
		activation = start.Add(100 * time.Second)
		restart    = start.Add(120 * time.Second)
	)

	var (
		validationID = ids.GenerateTestID()
		nodeID       = ids.GenerateTestNodeID()
		subnetID     = ids.GenerateTestID()
		height       uint64
	)
	vdr := &validators.GetCurrentValidatorOutput{
		ValidationID: validationID,
		NodeID:       nodeID,
		StartTime:    uint64(start.Unix()),
		IsActive:     false,
	}
	validatorState := &validatorstest.State{
		GetCurrentValidatorSetF: func(context.Context, ids.ID) (map[ids.ID]*validators.GetCurrentValidatorOutput, uint64, error) {
			return map[ids.ID]*validators.GetCurrentValidatorOutput{validationID: vdr}, height, nil
		},
	}

	db := memdb.New()
	clock := &mockable.Clock{}
	clock.Set(start)
	uptimeTracker, err := New(validatorState, subnetID, db, clock)
	require.NoError(t, err, "New()")
	require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)
	require.NoErrorf(t, uptimeTracker.Connect(nodeID), "%T.Connect(%s)", uptimeTracker, nodeID)

	clock.Set(activation)
	vdr.IsActive = true
	height++
	require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync() after activation", uptimeTracker)

	// The tracker is restarted without calling Shutdown. The validator is
	// credited for the time since it was activated, as we can't know whether it
	// was online after the crash.
	t.Run("restart", func(t *testing.T) {
		clock.Set(restart)
		uptimeTracker, err = New(validatorState, subnetID, db, clock)
		require.NoError(t, err, "New()")
		require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)

		uptime, lastUpdated, err := uptimeTracker.GetUptime(validationID)
		require.NoErrorf(t, err, "%T.GetUptime()", uptimeTracker)
		require.Equalf(t, restart.Sub(activation), uptime, "%T.GetUptime() uptime", uptimeTracker)
		require.Equalf(t, restart, lastUpdated, "%T.GetUptime() lastUpdated", uptimeTracker)
	})
}

// TestUptimeTracker_DeactivatedBeforeCrash ensures that a validator observed
// as inactive is not credited for that time if the tracker restarts without
// shutting down and finds the validator active again.
func TestUptimeTracker_DeactivatedBeforeCrash(t *testing.T) {
	var (
		start        = time.Unix(0, 0)
		deactivation = start.Add(10 * time.Second)
		lastSync     = start.Add(100 * time.Second)
		restart      = start.Add(120 * time.Second)
	)

	var (
		validationID = ids.GenerateTestID()
		nodeID       = ids.GenerateTestNodeID()
		subnetID     = ids.GenerateTestID()
		height       uint64
	)
	vdr := &validators.GetCurrentValidatorOutput{
		ValidationID: validationID,
		NodeID:       nodeID,
		StartTime:    uint64(start.Unix()),
		IsActive:     true,
	}
	validatorState := &validatorstest.State{
		GetCurrentValidatorSetF: func(context.Context, ids.ID) (map[ids.ID]*validators.GetCurrentValidatorOutput, uint64, error) {
			return map[ids.ID]*validators.GetCurrentValidatorOutput{validationID: vdr}, height, nil
		},
	}

	db := memdb.New()
	clock := &mockable.Clock{}
	clock.Set(start)
	uptimeTracker, err := New(validatorState, subnetID, db, clock)
	require.NoError(t, err, "New()")
	require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)
	require.NoErrorf(t, uptimeTracker.Connect(nodeID), "%T.Connect(%s)", uptimeTracker, nodeID)

	clock.Set(deactivation)
	vdr.IsActive = false
	height++
	require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync() after deactivation", uptimeTracker)

	clock.Set(lastSync)
	height++
	require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync() while inactive", uptimeTracker)

	// The tracker is restarted without calling Shutdown. The validator is
	// credited for the time since it was last observed as inactive, as we
	// can't know whether it was active and online after the crash.
	t.Run("restart", func(t *testing.T) {
		clock.Set(restart)
		vdr.IsActive = true
		height++
		uptimeTracker, err = New(validatorState, subnetID, db, clock)
		require.NoError(t, err, "New()")
		require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)

		want := deactivation.Sub(start) + restart.Sub(lastSync)
		uptime, lastUpdated, err := uptimeTracker.GetUptime(validationID)
		require.NoErrorf(t, err, "%T.GetUptime()", uptimeTracker)
		require.Equalf(t, want, uptime, "%T.GetUptime() uptime", uptimeTracker)
		require.Equalf(t, restart, lastUpdated, "%T.GetUptime() lastUpdated", uptimeTracker)
	})
}

// TestUptimeTracker_RemoveDisconnectedValidator ensures that removing a
// validator with a pending uptime update is reflected on restart.
func TestUptimeTracker_RemoveDisconnectedValidator(t *testing.T) {
	var (
		height uint64
		start  time.Time
	)

	var (
		subnetID              = ids.GenerateTestID()
		removedValidationID   = ids.GenerateTestID()
		removedNodeID         = ids.GenerateTestNodeID()
		remainingValidationID = ids.GenerateTestID()
		remainingNodeID       = ids.GenerateTestNodeID()
	)

	removedValidator := &validators.GetCurrentValidatorOutput{
		ValidationID: removedValidationID,
		NodeID:       removedNodeID,
		StartTime:    uint64(start.Unix()),
		IsActive:     true,
	}
	remainingValidator := &validators.GetCurrentValidatorOutput{
		ValidationID: remainingValidationID,
		NodeID:       remainingNodeID,
		StartTime:    uint64(start.Unix()),
		IsActive:     true,
	}
	currentValidators := map[ids.ID]*validators.GetCurrentValidatorOutput{
		removedValidationID:   removedValidator,
		remainingValidationID: remainingValidator,
	}

	validatorState := &validatorstest.State{
		GetCurrentValidatorSetF: func(context.Context, ids.ID) (map[ids.ID]*validators.GetCurrentValidatorOutput, uint64, error) {
			return currentValidators, height, nil
		},
	}

	db := memdb.New()
	clock := &mockable.Clock{}
	clock.Set(start)
	uptimeTracker, err := New(validatorState, subnetID, db, clock)
	require.NoError(t, err, "New()")

	require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)
	require.NoErrorf(t, uptimeTracker.Connect(removedNodeID), "%T.Connect(%s)", uptimeTracker, removedNodeID)
	require.NoErrorf(t, uptimeTracker.Connect(remainingNodeID), "%T.Connect(%s)", uptimeTracker, remainingNodeID)

	// The node disconnects, leaving a pending uptime update, and the validator
	// is removed from the P-chain before the next Sync.
	clock.Set(start.Add(10 * time.Second))
	require.NoErrorf(t, uptimeTracker.Disconnect(removedNodeID), "%T.Disconnect(%s)", uptimeTracker, removedNodeID)
	delete(currentValidators, removedValidationID)
	height = 1
	require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync() after removing a disconnected validator", uptimeTracker)

	clock.Set(start.Add(20 * time.Second))
	require.NoErrorf(t, uptimeTracker.Shutdown(), "%T.Shutdown()", uptimeTracker)

	t.Run("restart", func(t *testing.T) {
		uptimeTracker, err = New(validatorState, subnetID, db, clock)
		require.NoError(t, err, "New()")

		_, _, err = uptimeTracker.GetUptime(removedValidationID)
		require.ErrorIsf(t, err, ErrValidationIDNotFound, "%T.GetUptime() of removed validator", uptimeTracker)

		require.NoErrorf(t, uptimeTracker.Sync(t.Context()), "%T.Sync()", uptimeTracker)

		uptime, lastUpdated, err := uptimeTracker.GetUptime(remainingValidationID)
		require.NoErrorf(t, err, "%T.GetUptime() of remaining validator", uptimeTracker)
		require.Equalf(t, 20*time.Second, uptime, "%T.GetUptime() uptime of remaining validator", uptimeTracker)
		require.Equalf(t, start.Add(20*time.Second), lastUpdated, "%T.GetUptime() lastUpdated of remaining validator", uptimeTracker)
	})
}

func TestUptimeTracker_Start(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var (
			first  = ids.GenerateTestID()
			second = ids.GenerateTestID()

			current atomic.Pointer[map[ids.ID]*validators.GetCurrentValidatorOutput]
			height  atomic.Uint64 // bumped with every change to current
			fetches atomic.Uint64
		)
		setValidators := func(validationIDs ...ids.ID) {
			vdrs := make(map[ids.ID]*validators.GetCurrentValidatorOutput)
			for _, id := range validationIDs {
				vdrs[id] = &validators.GetCurrentValidatorOutput{
					ValidationID: id,
					NodeID:       ids.GenerateTestNodeID(),
					IsActive:     true,
				}
			}
			current.Store(&vdrs)
			height.Add(1)
		}
		setValidators(first)

		validatorState := &validatorstest.State{
			GetCurrentValidatorSetF: func(context.Context, ids.ID) (map[ids.ID]*validators.GetCurrentValidatorOutput, uint64, error) {
				fetches.Add(1)
				return *current.Load(), height.Load(), nil
			},
		}
		tracker, err := New(validatorState, ids.GenerateTestID(), memdb.New(), &mockable.Clock{})
		require.NoError(t, err, "New()")

		const period = time.Minute
		for range 2 {
			require.NoErrorf(t, tracker.Start(t.Context(), period, logging.NoLog{}), "%T.Start()", tracker)
		}
		require.Equalf(t, uint64(1), fetches.Load(), "validator set fetches after calling %T.Start() twice", tracker)
		_, _, err = tracker.GetUptime(first)
		require.NoErrorf(t, err, "%T.GetUptime(%s) after Start()", tracker, first)

		setValidators(first, second)
		_, _, err = tracker.GetUptime(second)
		require.ErrorIsf(t, err, ErrValidationIDNotFound, "%T.GetUptime(%s) before the next period", tracker, second)

		time.Sleep(period)
		synctest.Wait()
		_, _, err = tracker.GetUptime(second)
		require.NoErrorf(t, err, "%T.GetUptime(%s) after a period", tracker, second)

		// [synctest.Test] fails if the sync loop outlives Shutdown.
		require.NoErrorf(t, tracker.Shutdown(), "%T.Shutdown()", tracker)
	})
}

func TestUptimeTracker_ShutdownDuringSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var started atomic.Bool
		validatorState := &validatorstest.State{
			GetCurrentValidatorSetF: func(ctx context.Context, _ ids.ID) (map[ids.ID]*validators.GetCurrentValidatorOutput, uint64, error) {
				if started.Load() {
					<-ctx.Done() // block until Shutdown cancels the background sync
					return nil, 0, ctx.Err()
				}
				return nil, 0, nil
			},
		}
		tracker, err := New(validatorState, ids.GenerateTestID(), memdb.New(), &mockable.Clock{})
		require.NoError(t, err, "New()")

		const period = time.Minute
		log := loggingtest.NewRecorder(logging.Error)
		require.NoErrorf(t, tracker.Start(t.Context(), period, log), "%T.Start()", tracker)
		started.Store(true)

		time.Sleep(period)
		synctest.Wait()
		require.NoErrorf(t, tracker.Shutdown(), "%T.Shutdown()", tracker)
		require.Emptyf(t, log.Records, "errors logged by %T.Start() loop", tracker)
	})
}
