// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
)

// Sign returns signer's signature over msg, in the form [CheckSignature]
// verifies.
//
// RSA and ECDSA keys sign the SHA-256 hash of msg. ML-DSA keys sign msg itself,
// with an empty context.
func Sign(signer crypto.Signer, msg []byte) ([]byte, error) {
	// Wrapped signers, such as HSM or KMS clients, hide the private key's type,
	// so the algorithm is read from the public key.
	if _, ok := signer.Public().(*mldsa.PublicKey); ok {
		return signer.Sign(rand.Reader, msg, &mldsa.Options{})
	}
	hash := sha256.Sum256(msg)
	return signer.Sign(rand.Reader, hash[:], crypto.SHA256)
}
