// (c) 2019-2020, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package crypto

import (
	"crypto/rand"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/hashing"
	"github.com/dhrubabasu/circl/sign/dilithium"
	"github.com/dhrubabasu/circl/sign/dilithium/mode4"
)

// DILITHIUM4SigLen is the number of bytes in a dilithium_4 signature
const DILITHIUM4SigLen int = 3366 // dilithium.Mode4.SignatureSize()

// FactoryDILITHIUM4 ...
type FactoryDILITHIUM4 struct{}

// NewPrivateKey implements the Factory interface
func (*FactoryDILITHIUM4) NewPrivateKey() (PrivateKey, error) {
	_, sk, err := mode4.GenerateKey(rand.Reader)
	return &PrivateKeyDILITHIUM4{sk: sk}, err
}

// ToPublicKey implements the Factory interface
func (*FactoryDILITHIUM4) ToPublicKey(b []byte) (PublicKey, error) {
	pk := dilithium.Mode4.PublicKeyFromBytes(b).(*mode4.PublicKey)
	return &PublicKeyDILITHIUM4{pk: pk}, nil
}

// ToPrivateKey implements the Factory interface
func (*FactoryDILITHIUM4) ToPrivateKey(b []byte) (PrivateKey, error) {
	sk := dilithium.Mode4.PrivateKeyFromBytes(b).(*mode4.PrivateKey)
	return &PrivateKeyDILITHIUM4{sk: sk}, nil
}

// PublicKeyDILITHIUM4 ...
type PublicKeyDILITHIUM4 struct {
	pk    *mode4.PublicKey
	addr  ids.ShortID
	bytes []byte
}

// Verify implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) Verify(msg, sig []byte) bool {
	return k.VerifyHash(hashing.ComputeHash256(msg), sig)
}

// VerifyHash implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) VerifyHash(hash, sig []byte) bool {
	return mode4.Verify(k.pk, hash, sig)
}

// Address implements the PublicKey interface
// TODO: What is the correct way to return an error here? We don't want to use a qsafe address
func (k *PublicKeyDILITHIUM4) Address() ids.ShortID {
	return ids.ShortID{}
}

// Bytes implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) Bytes() []byte {
	if k.bytes == nil {
		k.bytes = (*k.pk).Bytes()
	}
	return k.bytes
}

// PrivateKeyDILITHIUM4 ...
type PrivateKeyDILITHIUM4 struct {
	sk    *mode4.PrivateKey
	pk    *PublicKeyDILITHIUM4
	bytes []byte
}

// PublicKey implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) PublicKey() PublicKey {
	if k.pk == nil {
		k.pk = &PublicKeyDILITHIUM4{pk: (*k.sk).Public().(*mode4.PublicKey)}
	}
	return k.pk
}

// Sign implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) Sign(msg []byte) ([]byte, error) {
	return k.SignHash(hashing.ComputeHash256(msg))
}

// SignHash implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) SignHash(hash []byte) ([]byte, error) {
	sig := [DILITHIUM4SigLen]byte{}
	mode4.SignTo(k.sk, hash, sig[:])
	return sig[:], nil
}

// Bytes implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) Bytes() []byte {
	return (*k.sk).Bytes()
}
