// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package warp handles the parsing, verification, and storage of Avalanche Warp
// Messages.
package warp

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/ava-labs/libevm/common"
	"github.com/ava-labs/libevm/core/types"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/ava-labs/avalanchego/graft/evm/precompileconfig"
	"github.com/ava-labs/avalanchego/graft/evm/predicate"
	"github.com/ava-labs/avalanchego/snow"
	"github.com/ava-labs/avalanchego/snow/engine/snowman/block"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/set"

	corethwarp "github.com/ava-labs/avalanchego/graft/coreth/precompile/contracts/warp"
	avalanchewarp "github.com/ava-labs/avalanchego/vms/platformvm/warp"
)

// FromReceipts returns the outbound messages included in receipts.
func FromReceipts(rs types.Receipts) ([]*avalanchewarp.UnsignedMessage, error) {
	var messages []*avalanchewarp.UnsignedMessage
	for _, r := range rs {
		for _, log := range r.Logs {
			if log.Address != corethwarp.ContractAddress {
				continue
			}

			m, err := corethwarp.UnpackSendWarpEventDataToMessage(log.Data)
			if err != nil {
				return nil, fmt.Errorf("parsing log data into warp message (TxHash: %s, LogIndex: %d): %w", log.TxHash, log.Index, err)
			}
			messages = append(messages, m)
		}
	}
	return messages, nil
}

var errNoBlockContext = errors.New("no block context")

// Config configures how received messages are verified. The zero value is
// the C-Chain's.
type Config struct {
	QuorumNumerator              uint64 // 0 means 67
	RequirePrimaryNetworkSigners bool
}

// MessagesFromAccessList returns the Warp messages in list, in order.
func MessagesFromAccessList(list types.AccessList) []predicate.Predicate {
	var messages []predicate.Predicate
	for _, tuple := range list {
		if tuple.Address == corethwarp.ContractAddress {
			messages = append(messages, tuple.StorageKeys)
		}
	}
	return messages
}

// VerifyBlock verifies the Warp messages of every transaction in a post-Durango
// block.
func VerifyBlock(
	snowContext *snow.Context,
	blockContext *block.Context, // MAY be nil
	cfg Config,
	txs []*types.Transaction,
) (predicate.BlockResults, error) {
	type result = lazyEntry[common.Hash, predicate.PrecompileResults]
	var (
		results = make([]result, 0, len(txs))
		eg      = &errgroup.Group{}
		pc      = &precompileconfig.PredicateContext{
			SnowCtx:            snowContext,
			ProposerVMBlockCtx: blockContext,
		}
	)
	eg.SetLimit(runtime.GOMAXPROCS(0))
	for _, tx := range txs {
		messages := MessagesFromAccessList(tx.AccessList())
		if len(messages) == 0 {
			continue
		}
		if blockContext == nil {
			// This can never happen after scheduling any goroutines, so this
			// doesn't leak goroutines.
			//
			// This check exists inside the loop rather than outside so that we
			// don't require a non-nil block context when there are no Warp
			// messages to verify.
			return nil, errNoBlockContext
		}
		results = append(results, result{
			key:   tx.Hash(),
			value: verifyTx(pc, cfg, messages, eg),
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, fmt.Errorf("waiting for results: %w", err)
	}
	return collect(results), nil
}

type (
	// lazy defers the evaluation of a value.
	lazy[T any]         = func() T
	lazyEntry[K, V any] struct {
		key   K
		value lazy[V]
	}
)

// collect resolves each entry's lazy value into a map. It returns nil if there
// are no entries.
func collect[K comparable, V any](entries []lazyEntry[K, V]) map[K]V {
	if len(entries) == 0 {
		return nil
	}
	m := make(map[K]V, len(entries))
	for _, e := range entries {
		m[e.key] = e.value()
	}
	return m
}

// verifyTx enqueues the verification of a transaction's Warp messages onto eg.
// Each message is verified in its own goroutine.
//
// The results MUST be collected after eg.Wait has returned.
func verifyTx(
	pc *precompileconfig.PredicateContext,
	cfg Config,
	messages []predicate.Predicate,
	eg *errgroup.Group,
) lazy[predicate.PrecompileResults] {
	failures := make([]bool, len(messages))
	for i, msg := range messages {
		eg.Go(func() error {
			valid, err := verifyMessage(pc, cfg, msg)
			failures[i] = !valid
			return err
		})
	}
	return func() predicate.PrecompileResults {
		r := set.NewBits()
		for i, failed := range failures {
			if failed {
				r.Add(i)
			}
		}
		return predicate.PrecompileResults{corethwarp.ContractAddress: r}
	}
}

// verifyMessage reports whether pred is a valid Warp message. It is a copy of
// [corethwarp.Config.VerifyPredicate] that only errors if the validator sets
// can't be retrieved.
func verifyMessage(
	pc *precompileconfig.PredicateContext,
	cfg Config,
	pred predicate.Predicate,
) (valid bool, _ error) {
	unpackedPredicateBytes, err := pred.Bytes()
	if err != nil {
		return false, nil //nolint:nilerr // invalid message
	}

	warpMsg, err := avalanchewarp.ParseMessage(unpackedPredicateBytes)
	if err != nil {
		return false, nil //nolint:nilerr // invalid message
	}

	quorumNumerator := corethwarp.WarpDefaultQuorumNumerator
	if cfg.QuorumNumerator != 0 {
		quorumNumerator = cfg.QuorumNumerator
	}

	pc.SnowCtx.Log.Debug("verifying warp message",
		zap.Stringer("warpMsg", warpMsg),
		zap.Uint64("quorumNum", quorumNumerator),
		zap.Uint64("quorumDenom", corethwarp.WarpQuorumDenominator),
	)

	sourceSubnetID, err := pc.SnowCtx.ValidatorState.GetSubnetID(
		context.TODO(),
		warpMsg.SourceChainID,
	)
	if err != nil {
		pc.SnowCtx.Log.Debug("failed to retrieve subnetID for chain",
			zap.Stringer("msgID", warpMsg.ID()),
			zap.Stringer("chainID", warpMsg.SourceChainID),
			zap.Error(err),
		)
		return false, nil
	}

	if sourceSubnetID == constants.PrimaryNetworkID {
		// The P-Chain is always synced, so its messages never need primary
		// network signers.
		if !cfg.RequirePrimaryNetworkSigners || warpMsg.SourceChainID == constants.PlatformChainID {
			sourceSubnetID = pc.SnowCtx.SubnetID
		}
	}

	height := pc.ProposerVMBlockCtx.PChainHeight
	validatorSets, err := pc.SnowCtx.ValidatorState.GetWarpValidatorSets(context.TODO(), height)
	if err != nil {
		pc.SnowCtx.Log.Debug("failed to retrieve canonical validator sets",
			zap.Stringer("msgID", warpMsg.ID()),
			zap.Stringer("subnetID", sourceSubnetID),
			zap.Error(err),
		)
		return false, fmt.Errorf("getting warp validator sets at P-Chain height %d: %w", height, err)
	}
	validatorSet, ok := validatorSets[sourceSubnetID]
	if !ok {
		return false, nil
	}

	err = warpMsg.Signature.Verify(
		&warpMsg.UnsignedMessage,
		pc.SnowCtx.NetworkID,
		validatorSet,
		quorumNumerator,
		corethwarp.WarpQuorumDenominator,
	)
	if err != nil {
		pc.SnowCtx.Log.Debug("failed to verify warp signature",
			zap.Stringer("msgID", warpMsg.ID()),
			zap.Error(err),
		)
		return false, nil
	}
	return true, nil
}
