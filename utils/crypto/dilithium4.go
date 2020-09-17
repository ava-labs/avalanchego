// (c) 2019-2020, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package crypto

import (
	"github.com/ava-labs/avalanchego/ids"
	"github.com/open-quantum-safe/liboqs-go/oqs"
)

const (
	sigName = "DILITHIUM_4"

	// DILITHIUM4SigLen is the number of bytes in a dilithium_4 signature
	DILITHIUM4SigLen = 3366
)

// FactoryDILITHIUM4 ...
type FactoryDILITHIUM4 struct{}

// NewPrivateKey implements the Factory interface
func (*FactoryDILITHIUM4) NewPrivateKey() (PrivateKey, error) {
	signer := oqs.Signature{}

	if err := signer.Init(sigName, nil); err != nil {
		return nil, err
	}

	pubKey, err := signer.GenerateKeyPair()

	if err != nil {
		return nil, err
	}

	return &PrivateKeyDILITHIUM4{
		sk: signer.ExportSecretKey(),
		pk: &PublicKeyDILITHIUM4{pk: pubKey},
	}, nil
}

// ToPublicKey implements the Factory interface
func (*FactoryDILITHIUM4) ToPublicKey(b []byte) (PublicKey, error) {
	return &PublicKeyDILITHIUM4{pk: b}, nil
}

// ToPrivateKey implements the Factory interface
func (*FactoryDILITHIUM4) ToPrivateKey(b []byte) (PrivateKey, error) {
	return &PrivateKeyDILITHIUM4{sk: b}, nil
}

// PublicKeyDILITHIUM4 ...
type PublicKeyDILITHIUM4 struct {
	pk []byte
}

// Verify implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) Verify(msg, sig []byte) bool {
	verifier := oqs.Signature{}

	if err := verifier.Init(sigName, nil); err != nil {
		panic(err)
	}

	isValid, err := verifier.Verify(msg, sig, k.pk)

	if err != nil {
		panic(err)
	}

	return isValid
}

// VerifyHash implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) VerifyHash(hash, sig []byte) bool { return k.Verify(hash, sig) }

// Address implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) Address() ids.ShortID {
	// TODO: What is the correct way to return an error here? We don't want to use a qsafe address
	return ids.ShortID{}
}

// Bytes implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) Bytes() []byte { return k.pk }

// PrivateKeyDILITHIUM4 ...
type PrivateKeyDILITHIUM4 struct {
	sk []byte
	pk *PublicKeyDILITHIUM4
}

// PublicKey implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) PublicKey() PublicKey { return k.pk }

// Sign implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) Sign(msg []byte) ([]byte, error) {
	signer := oqs.Signature{}

	if err := signer.Init(sigName, k.sk); err != nil {
		return nil, err
	}

	return signer.Sign(msg)
}

// SignHash implements the PrivateKey interface
func (k PrivateKeyDILITHIUM4) SignHash(hash []byte) ([]byte, error) { return k.Sign(hash) }

// Bytes implements the PrivateKey interface
func (k PrivateKeyDILITHIUM4) Bytes() []byte { return k.sk }
