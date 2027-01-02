// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/rsa"
	"fmt"
)

type Certificate struct {
	Raw       []byte
	PublicKey crypto.PublicKey
}

// KeyType returns the name of the certificate's public key algorithm,
// including the RSA key size, ECDSA curve, or ML-DSA parameter set.
func (c *Certificate) KeyType() string {
	switch pk := c.PublicKey.(type) {
	case *rsa.PublicKey:
		return fmt.Sprintf("RSA-%d", pk.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA-" + pk.Curve.Params().Name
	case *mldsa.PublicKey:
		return pk.Parameters().String()
	default:
		return fmt.Sprintf("unknown key type %T", pk)
	}
}
