// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package customtypes

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/ava-labs/avalanchego/upgrade"
	"github.com/ava-labs/avalanchego/utils/wrappers"
	"github.com/ava-labs/avalanchego/vms/evm/imp/dynamic"
	"github.com/ava-labs/avalanchego/vms/evm/imp/warp/message"

	ethtypes "github.com/ava-labs/libevm/core/types"
)

// PredicateResults returns the parsed predicate results from [ethtypes.Header],
// caching them on h. If the field is empty, or cannot be parsed, nil is
// returned. The [ethtypes.Header.Extra] field MUST be the same for each call
// to a given header.
func PredicateResults(h *ethtypes.Header, u upgrade.Upgrade) message.BlockResults {
	predicateBytes := predicateBytesFromExtra(u, h.Extra)
	if len(predicateBytes) == 0 {
		return nil
	}

	cache := &GetHeaderExtra(h).predicateResults
	if results := cache.Load(); results != nil {
		return *results
	}

	// results were already verified for canonical execution
	results, _ := message.ParseBlockResults(predicateBytes)
	cache.Store(&results)
	return results
}

// Sizes of the fee state that prefixes the extra data of pre-Helicon headers.
const (
	ap3WindowSize   = 10 * wrappers.LongLen
	acp176StateSize = 3 * wrappers.LongLen // capacity, excess, target excess
)

// predicateBytesFromExtra returns the predicate result bytes from the header's
// extra data. If the extra data is not long enough, an empty slice is returned.
func predicateBytesFromExtra(u upgrade.Upgrade, extra []byte) []byte {
	offset := predicateBytesOffset(u)
	// Prior to Durango, the VM enforces the extra data is smaller than or equal
	// to `offset`.
	// After Durango, the VM pre-verifies the extra data past `offset` is valid.
	if len(extra) <= offset {
		return nil
	}
	return extra[offset:]
}

func predicateBytesOffset(u upgrade.Upgrade) int {
	switch {
	case u >= upgrade.Helicon:
		return 0
	case u >= upgrade.Fortuna:
		return acp176StateSize
	default:
		return ap3WindowSize
	}
}

var ErrInsufficientFeeState = errors.New("insufficient length for ACP-176 fee state")

// TargetExponentFromExtra returns the target exponent stored as the last field
// of the ACP-176 fee state prefixing the extra data of Fortuna through
// pre-Helicon headers.
func TargetExponentFromExtra(extra []byte) (dynamic.TargetExponent, error) {
	if len(extra) < acp176StateSize {
		return 0, fmt.Errorf("%w: expected at least %d bytes but got %d bytes",
			ErrInsufficientFeeState,
			acp176StateSize,
			len(extra),
		)
	}
	const targetIndex = acp176StateSize - wrappers.LongLen
	return dynamic.TargetExponent(binary.BigEndian.Uint64(extra[targetIndex:])), nil
}
