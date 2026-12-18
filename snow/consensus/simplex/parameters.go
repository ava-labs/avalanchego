// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"errors"
	"fmt"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/ids"
)

var ErrInvalidParameters = errors.New("simplex parameters must be valid")

type ValidatorInfo struct {
	NodeID ids.NodeID `json:"nodeID" yaml:"nodeID"`

	// PublicKey is the public key of the validator.
	// It should be in the compressed public key format.
	PublicKey []byte `json:"publicKey" yaml:"publicKey"`

	// Weight is the validator's consensus weight.
	Weight uint64 `json:"weight" yaml:"weight"`
}

type Parameters struct {
	simplex.ParameterConfig `yaml:",inline"`

	InitialValidators []ValidatorInfo `json:"initialValidators" yaml:"initialValidators"`
}

func (p Parameters) Verify() error {
	if err := p.ParameterConfig.Verify(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidParameters, err)
	}
	// TODO: we need to validate InitialValidators contains only unique nodes with valid keys.
	// See: https://github.com/ava-labs/avalanchego/issues/5023
	if len(p.InitialValidators) == 0 {
		return fmt.Errorf("%w: initialValidators must be non-empty", ErrInvalidParameters)
	}
	return nil
}
