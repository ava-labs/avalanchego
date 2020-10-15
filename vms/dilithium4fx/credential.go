// (c) 2019-2020, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package dilithium4fx

import (
	"errors"

	"github.com/ava-labs/avalanchego/utils/crypto"
)

var (
	errNilCredential = errors.New("nil credential")
)

// Credential ...
type Credential struct {
	Sigs  [][crypto.DILITHIUM4SigLen]byte  `serialize:"true" json:"signatures"`
	PKeys [][crypto.DILITHIUM4PKeyLen]byte `serialize:"true" json:"pubkeys"`
}

// Verify ...
func (cr *Credential) Verify() error {
	switch {
	case cr == nil:
		return errNilCredential
	default:
		return nil
	}
}
