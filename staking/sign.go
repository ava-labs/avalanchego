// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
)

// ML-DSA signatures by a staking key are bound to a context string naming the
// message signed. Each use of the staking key MUST have its own context, and a
// change to a message's format MUST change its context's version suffix.
const (
	IPClaimContext = "avalanche/ip-claim/v1"
	BlockContext   = "avalanche/block/v1"
)

// Sign returns signer's signature over msg, in the form [CheckSignature]
// verifies.
//
// RSA and ECDSA keys sign the SHA-256 hash of msg and ignore context. ML-DSA
// keys sign msg itself, bound to context.
func Sign(signer crypto.Signer, msg []byte, context string) ([]byte, error) {
	// Wrapped signers, such as HSM or KMS clients, hide the private key's type,
	// so the algorithm is read from the public key.
	if _, ok := signer.Public().(*mldsa.PublicKey); ok {
		return signer.Sign(rand.Reader, msg, &mldsa.Options{Context: context})
	}
	hash := sha256.Sum256(msg)
	return signer.Sign(rand.Reader, hash[:], crypto.SHA256)
}
