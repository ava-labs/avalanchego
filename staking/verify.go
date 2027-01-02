// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/mldsa"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
)

var (
	ErrUnsupportedAlgorithm     = errors.New("staking: cannot verify signature: unsupported algorithm")
	ErrECDSAVerificationFailure = errors.New("staking: ECDSA verification failure")
	ErrMLDSAVerificationFailure = errors.New("staking: ML-DSA verification failure")
)

// CheckSignature verifies that the signature is a valid signature over signed
// from the certificate.
//
// RSA and ECDSA signatures are over the SHA-256 hash of msg, and context is
// ignored. ML-DSA signatures are over msg itself, bound to context.
//
// Ref: https://github.com/golang/go/blob/go1.19.12/src/crypto/x509/x509.go#L793-L797
// Ref: https://github.com/golang/go/blob/go1.19.12/src/crypto/x509/x509.go#L816-L879
func CheckSignature(cert *Certificate, msg []byte, signature []byte, context string) error {
	switch pub := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		hash := sha256.Sum256(msg)
		return rsa.VerifyPKCS1v15(pub, crypto.SHA256, hash[:], signature)
	case *ecdsa.PublicKey:
		hash := sha256.Sum256(msg)
		if !ecdsa.VerifyASN1(pub, hash[:], signature) {
			return ErrECDSAVerificationFailure
		}
		return nil
	case *mldsa.PublicKey:
		if err := mldsa.Verify(pub, msg, signature, &mldsa.Options{Context: context}); err != nil {
			return fmt.Errorf("%w: %w", ErrMLDSAVerificationFailure, err)
		}
		return nil
	default:
		return ErrUnsupportedAlgorithm
	}
}
