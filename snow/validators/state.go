// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package validators

import (
	"context"
	"errors"
	"sync"

	"github.com/ava-labs/avalanchego/cache"
	"github.com/ava-labs/avalanchego/cache/lru"
	"github.com/ava-labs/avalanchego/ids"
)

const (
	validatorSetsCacheSize = 8
	subnetIDsCacheSize     = 4096 // At 64 bytes per entry, this is ~256 KB
)

var (
	_ State = (*lockedState)(nil)
	_ State = (*cachedState)(nil)

	ErrUnfinalizedHeight = errors.New("validator set height not yet finalized")
	// ErrL1ValidatorSetNotIndexed is returned by [State.GetL1ValidatorSet] when
	// this node didn't index the heights needed to reconstruct the set at the
	// requested height.
	ErrL1ValidatorSetNotIndexed = errors.New("L1 validator set is not indexed")
	// ErrNotL1 is returned by [State.GetL1ValidatorSet] when the subnet has no
	// L1 validators at the requested height. An L1 always has at least one
	// validator, so the subnet was not an L1 at that height.
	ErrNotL1 = errors.New("subnet is not an L1")
)

// State allows the lookup of validator sets on specified subnets at the
// requested P-chain height.
type State interface {
	// GetMinimumHeight returns the minimum height of the block still in the
	// proposal window.
	GetMinimumHeight(context.Context) (uint64, error)
	// GetCurrentHeight returns the current height of the P-chain.
	GetCurrentHeight(context.Context) (uint64, error)

	// GetSubnetID returns the subnetID of the provided chain.
	GetSubnetID(ctx context.Context, chainID ids.ID) (ids.ID, error)

	// GetWarpValidatorSets returns the canonical warp validator set for all
	// subnets at the requested P-chain height.
	//
	// If a subnet is not present in the returned map, that indicates that the
	// subnet is not currently able to produce valid warp message signatures.
	//
	// The returned map should not be modified.
	GetWarpValidatorSets(ctx context.Context, height uint64) (map[ids.ID]WarpSet, error)

	// GetValidatorSet returns the validators of the provided subnet at the
	// requested P-chain height.
	// The returned map should not be modified.
	GetValidatorSet(
		ctx context.Context,
		height uint64,
		subnetID ids.ID,
	) (map[ids.NodeID]*GetValidatorOutput, error)

	// GetCurrentValidatorSet returns the current validators of the provided subnet
	// and the current P-Chain height.
	// Map is keyed by ValidationID.
	GetCurrentValidatorSet(
		ctx context.Context,
		subnetID ids.ID,
	) (map[ids.ID]*GetCurrentValidatorOutput, uint64, error)

	// GetL1ValidatorSet returns every L1 validator of the provided subnet,
	// active or inactive, at the requested P-chain height. Unlike
	// [State.GetValidatorSet], inactive validators are returned with their own
	// NodeID and public key rather than merged under [ids.EmptyNodeID], and
	// legacy subnet validators are not included.
	//
	// The set is rebuilt from an index that a node writes as it accepts
	// P-chain blocks, and that is not backfilled. So a node can answer for:
	//   - every height, if it bootstrapped the P-chain from genesis with a
	//     version that writes the index;
	//   - otherwise, every height from its last accepted block when it first
	//     started such a version, or, if it later accepted blocks with a
	//     version that doesn't write the index, from its last accepted block
	//     when it started such a version again.
	//
	// For any other height it returns [ErrL1ValidatorSetNotIndexed]. That
	// depends on the node's history rather than on the height alone, so a
	// caller that verifies blocks must not treat it as the block being
	// invalid. A node bootstrapped again from an empty database can answer for
	// every height.
	//
	// It returns [ErrUnfinalizedHeight] if the height isn't finalized yet,
	// [ErrL1ValidatorSetNotIndexed] as described above, and [ErrNotL1] if the
	// subnet was not an L1 at the requested height. The returned set is never
	// empty.
	// The returned map should not be modified.
	GetL1ValidatorSet(
		ctx context.Context,
		height uint64,
		subnetID ids.ID,
	) (map[ids.NodeID]*GetValidatorOutput, error)
}

type lockedState struct {
	lock sync.Locker
	s    State
}

func NewLockedState(lock sync.Locker, s State) State {
	return &lockedState{
		lock: lock,
		s:    s,
	}
}

func (s *lockedState) GetMinimumHeight(ctx context.Context) (uint64, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.s.GetMinimumHeight(ctx)
}

func (s *lockedState) GetCurrentHeight(ctx context.Context) (uint64, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.s.GetCurrentHeight(ctx)
}

func (s *lockedState) GetSubnetID(ctx context.Context, chainID ids.ID) (ids.ID, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.s.GetSubnetID(ctx, chainID)
}

func (s *lockedState) GetValidatorSet(
	ctx context.Context,
	height uint64,
	subnetID ids.ID,
) (map[ids.NodeID]*GetValidatorOutput, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.s.GetValidatorSet(ctx, height, subnetID)
}

func (s *lockedState) GetWarpValidatorSets(
	ctx context.Context,
	height uint64,
) (map[ids.ID]WarpSet, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.s.GetWarpValidatorSets(ctx, height)
}

func (s *lockedState) GetCurrentValidatorSet(
	ctx context.Context,
	subnetID ids.ID,
) (map[ids.ID]*GetCurrentValidatorOutput, uint64, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.s.GetCurrentValidatorSet(ctx, subnetID)
}

func (s *lockedState) GetL1ValidatorSet(
	ctx context.Context,
	height uint64,
	subnetID ids.ID,
) (map[ids.NodeID]*GetValidatorOutput, error) {
	s.lock.Lock()
	defer s.lock.Unlock()

	return s.s.GetL1ValidatorSet(ctx, height, subnetID)
}

type noValidators struct {
	State
}

func NewNoValidatorsState(state State) State {
	return &noValidators{
		State: state,
	}
}

func (*noValidators) GetWarpValidatorSets(context.Context, uint64) (map[ids.ID]WarpSet, error) {
	return nil, nil
}

func (*noValidators) GetValidatorSet(context.Context, uint64, ids.ID) (map[ids.NodeID]*GetValidatorOutput, error) {
	return nil, nil
}

func (n *noValidators) GetCurrentValidatorSet(ctx context.Context, _ ids.ID) (map[ids.ID]*GetCurrentValidatorOutput, uint64, error) {
	height, err := n.GetCurrentHeight(ctx)
	return nil, height, err
}

func (*noValidators) GetL1ValidatorSet(context.Context, uint64, ids.ID) (map[ids.NodeID]*GetValidatorOutput, error) {
	return nil, nil
}

type cachedState struct {
	State

	// Caches the subnet ID for given blockchain IDs.
	// Key: blockchain ID
	// Value: subnet ID
	subnetIDsCache cache.Cacher[ids.ID, ids.ID]

	// Caches validators for all subnets at various heights.
	// Key: height
	// Value: mapping subnet ID -> validator set
	validatorSetsCache cache.Cacher[uint64, map[ids.ID]WarpSet]
}

func NewCachedState(state State) State {
	return &cachedState{
		State:              state,
		validatorSetsCache: lru.NewCache[uint64, map[ids.ID]WarpSet](validatorSetsCacheSize),
		subnetIDsCache:     lru.NewCache[ids.ID, ids.ID](subnetIDsCacheSize),
	}
}

func (c *cachedState) GetSubnetID(ctx context.Context, chainID ids.ID) (ids.ID, error) {
	if s, ok := c.subnetIDsCache.Get(chainID); ok {
		return s, nil
	}
	s, err := c.State.GetSubnetID(ctx, chainID)
	if err != nil {
		return ids.Empty, err
	}
	c.subnetIDsCache.Put(chainID, s)
	return s, nil
}

func (c *cachedState) GetWarpValidatorSets(
	ctx context.Context,
	height uint64,
) (map[ids.ID]WarpSet, error) {
	if s, ok := c.validatorSetsCache.Get(height); ok {
		return s, nil
	}

	s, err := c.State.GetWarpValidatorSets(ctx, height)
	if err != nil {
		return nil, err
	}
	c.validatorSetsCache.Put(height, s)
	return s, nil
}
