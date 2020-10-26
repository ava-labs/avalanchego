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

// CredTuple ...
type CredTuple struct {
	PubKey [crypto.DILITHIUM4PKeyLen]byte `serialize:"true" json:"publickey"`
	Sig    [crypto.DILITHIUM4SigLen]byte  `serialize:"true" json:"signature"`
}

// Credential ...
type Credential struct {
	Sigs []CredTuple `serialize:"true" json:"signatures"`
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
