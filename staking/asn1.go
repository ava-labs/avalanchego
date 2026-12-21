// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package staking

import (
	"crypto"
	"crypto/mldsa"
	"encoding/asn1"
	"fmt"

	// Explicitly import for the crypto.RegisterHash init side-effects.
	//
	// Ref: https://github.com/golang/go/blob/go1.19.12/src/crypto/x509/x509.go#L30-L34
	_ "crypto/sha256"
)

var (
	// Ref: https://github.com/golang/go/blob/go1.19.12/src/crypto/x509/x509.go#L433-L452
	//
	// RFC 3279, 2.3 Public Key Algorithms
	//
	//	pkcs-1 OBJECT IDENTIFIER ::== { iso(1) member-body(2) us(840)
	//		rsadsi(113549) pkcs(1) 1 }
	//
	// rsaEncryption OBJECT IDENTIFIER ::== { pkcs1-1 1 }
	oidPublicKeyRSA = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	// RFC 5480, 2.1.1 Unrestricted Algorithm Identifier and Parameters
	//
	//	id-ecPublicKey OBJECT IDENTIFIER ::= {
	//		iso(1) member-body(2) us(840) ansi-X9-62(10045) keyType(2) 1 }
	oidPublicKeyECDSA = asn1.ObjectIdentifier{1, 2, 840, 10045, 2, 1}
	// RFC 5758, 3.2 ECDSA Signature Algorithm
	//
	//	ecdsa-with-SHA256 OBJECT IDENTIFIER ::= { iso(1) member-body(2)
	//		us(840) ansi-X9-62(10045) signatures(4) ecdsa-with-SHA2(3) 2 }
	oidSignatureECDSAWithSHA256 = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}
	// RFC 9881, 2. Algorithm Identifiers
	//
	//	sigAlgs OBJECT IDENTIFIER ::= { joint-iso-itu-t(2) country(16) us(840)
	//		organization(1) gov(101) csor(3) nistAlgorithm(4) 3 }
	//
	// id-ml-dsa-44 OBJECT IDENTIFIER ::= { sigAlgs 17 }
	// id-ml-dsa-65 OBJECT IDENTIFIER ::= { sigAlgs 18 }
	// id-ml-dsa-87 OBJECT IDENTIFIER ::= { sigAlgs 19 }
	oidPublicKeyMLDSA44 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 3, 17}
	oidPublicKeyMLDSA65 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 3, 18}
	oidPublicKeyMLDSA87 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 3, 19}

	mldsaParameters = []mldsa.Parameters{
		mldsa.MLDSA44(),
		mldsa.MLDSA65(),
		mldsa.MLDSA87(),
	}
)

func init() {
	if !crypto.SHA256.Available() {
		panic(fmt.Sprintf("required hash %q is not available", crypto.SHA256))
	}

	// A node without ML-DSA would reject certificates that the rest of the
	// network accepts. Building with GOFIPS140=v1.0.0 selects a frozen crypto
	// module that predates ML-DSA.
	for _, params := range mldsaParameters {
		if _, err := mldsa.NewPublicKey(params, make([]byte, params.PublicKeySize())); err != nil {
			panic(fmt.Sprintf("required signature scheme %q is not available: %v", params, err))
		}
	}
}
