// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package uptimetracker

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/database"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/uptime"
	"github.com/ava-labs/avalanchego/snow/validators"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/set"
)

var ErrValidationIDNotFound = errors.New("validationID not found")

// UptimeTracker tracks uptime information for validators
type UptimeTracker struct {
	validatorState validators.State
	subnetID       ids.ID
	manager        uptime.Manager
	clock          uptime.Clock

	lock   sync.Mutex
	height uint64
	state  *state
	synced bool

	connectedPeers set.Set[ids.NodeID]
	// online is the set of nodes reported as connected to the uptime manager.
	// This includes all connected peers that are not inactive validators.
	online set.Set[ids.NodeID]

	// stopSyncing and syncing control the loop started by
	// [UptimeTracker.Start]. stopSyncing is nil until then.
	stopSyncing context.CancelFunc
	syncing     sync.WaitGroup
}

// New returns a new instance of UptimeTracker
func New(
	validatorState validators.State,
	subnetID ids.ID,
	db database.Database,
	clock uptime.Clock,
) (*UptimeTracker, error) {
	s, err := newState(db)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize state: %w", err)
	}

	return &UptimeTracker{
		validatorState: validatorState,
		subnetID:       subnetID,
		manager:        uptime.NewManager(s, clock),
		synced:         false,
		clock:          clock,
		state:          s,
	}, nil
}

// GetUptime returns the uptime of the validator corresponding to validationID
func (u *UptimeTracker) GetUptime(validationID ids.ID) (
	time.Duration,
	time.Time,
	error,
) {
	u.lock.Lock()
	defer u.lock.Unlock()

	nodeID, ok := u.state.getNodeID(validationID)
	if !ok {
		return 0, time.Time{}, fmt.Errorf(
			"%w: %s",
			ErrValidationIDNotFound,
			validationID,
		)
	}

	uptime, lastUpdated, err := u.manager.CalculateUptime(nodeID)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf(
			"failed to calculate uptime for validator %s: %w",
			validationID,
			err,
		)
	}

	return uptime, lastUpdated, nil
}

// Connect tracks the node to earn uptime as long as it is not an inactive
// validator.
func (u *UptimeTracker) Connect(nodeID ids.NodeID) error {
	u.lock.Lock()
	defer u.lock.Unlock()

	u.connectedPeers.Add(nodeID)
	return u.reconcile(nodeID)
}

// Disconnect marks a node as disconnected. Disconnected nodes are treated as
// offline and stop earning uptime.
func (u *UptimeTracker) Disconnect(nodeID ids.NodeID) error {
	u.lock.Lock()
	defer u.lock.Unlock()

	u.connectedPeers.Remove(nodeID)
	return u.reconcile(nodeID)
}

// Sync updates the validator set and writes our state. Sync starts tracking
// uptimes for all active validators the first time it is called.
func (u *UptimeTracker) Sync(ctx context.Context) error {
	u.lock.Lock()
	defer u.lock.Unlock()

	currentValidatorSet, height, err := u.validatorState.GetCurrentValidatorSet(
		ctx,
		u.subnetID,
	)
	if err != nil {
		return fmt.Errorf("failed to get current validator set: %w", err)
	}

	// Update validator set if we're behind
	if !u.synced || u.height < height {
		u.state.updateSet(currentValidatorSet, uint64(u.clock.UnixTime().Unix())) // #nosec G115 -- the clock is after the Unix epoch
		u.height = height
	}

	if !u.synced {
		// StartTracking credits the given nodes with uptime for the period
		// that was not observed.
		if err := u.manager.StartTracking(u.state.getActiveNodeIDs()); err != nil {
			return fmt.Errorf("start tracking validators: %w", err)
		}

		u.synced = true
	}

	// The validator state changed, so any node's online status may have
	// changed. Only connected nodes can be online.
	for nodeID := range u.connectedPeers {
		if err := u.reconcile(nodeID); err != nil {
			return err
		}
	}

	return u.state.writeModifications()
}

// Start calls [UptimeTracker.Sync], then repeats it every period until
// [UptimeTracker.Shutdown], logging errors. Later calls are no-ops. Start MUST
// NOT be called concurrently with Shutdown or after it.
func (u *UptimeTracker) Start(ctx context.Context, period time.Duration, log logging.Logger) error {
	if u.stopSyncing != nil {
		return nil
	}
	if err := u.Sync(ctx); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	u.stopSyncing = cancel
	u.syncing.Go(func() {
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				// An error after Shutdown cancels ctx is expected.
				if err := u.Sync(ctx); err != nil && ctx.Err() == nil {
					log.Error("syncing uptime tracker", zap.Error(err))
				}
			}
		}
	})
	return nil
}

// shouldBeOnline returns whether nodeID should be earning uptime
func (u *UptimeTracker) shouldBeOnline(nodeID ids.NodeID) bool {
	if !u.connectedPeers.Contains(nodeID) {
		return false
	}

	v, ok := u.state.getValidatorByNodeID(nodeID)
	return !ok || v.IsActive
}

// reconcile reports nodeID to the uptime manager as connected or disconnected
// if its online status differs from what was last reported. It MUST be called
// after any change to connectedPeers or to the validator state of nodeID.
func (u *UptimeTracker) reconcile(nodeID ids.NodeID) error {
	shouldBeOnline := u.shouldBeOnline(nodeID)
	isOnline := u.online.Contains(nodeID)
	switch {
	case shouldBeOnline && !isOnline:
		u.online.Add(nodeID)
		return u.manager.Connect(nodeID)
	case !shouldBeOnline && isOnline:
		u.online.Remove(nodeID)
		return u.manager.Disconnect(nodeID)
	}
	return nil
}

// Shutdown stops the loop started by [UptimeTracker.Start], if any, then stops
// tracking uptimes and writes our state.
func (u *UptimeTracker) Shutdown() error {
	if u.stopSyncing != nil {
		u.stopSyncing()
	}
	u.syncing.Wait()

	u.lock.Lock()
	defer u.lock.Unlock()

	if !u.synced {
		return nil
	}

	if err := u.manager.StopTracking(u.state.getNodeIDs()); err != nil {
		return fmt.Errorf("failed to stop uptime tracking: %w", err)
	}

	return u.state.writeModifications()
}
