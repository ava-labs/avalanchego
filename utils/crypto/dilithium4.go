// (c) 2019-2020, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package crypto

import (
	"crypto"
	"crypto/rand"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/hashing"
	"github.com/cloudflare/circl/sign/dilithium/mode4"
)

const (
	// DILITHIUM4SigLen is the number of bytes in a dilithium_4 signature
	DILITHIUM4SigLen int = 3366 // mode4.SignatureSize

	// DILITHIUM4PKeyLen is the number of bytes in a dilithium_4 public key
	DILITHIUM4PKeyLen int = 1760 // mode4.PublicKeySize

	// DILITHIUM4SeedSize is the number of bytes in a dilithium_4 seed
	DILITHIUM4SeedSize int = 32 // mode4.SeedSize
)

// FactoryDILITHIUM4 ...
type FactoryDILITHIUM4 struct{}

// NewPrivateKey implements the Factory interface
func (*FactoryDILITHIUM4) NewPrivateKey() (PrivateKey, error) {
	_, sk, err := mode4.GenerateKey(rand.Reader)
	return &PrivateKeyDILITHIUM4{sk: sk}, err
}

// ToPublicKey implements the Factory interface
func (*FactoryDILITHIUM4) ToPublicKey(b []byte) (PublicKey, error) {
	var pk mode4.PublicKey
	err := pk.UnmarshalBinary(b)
	return &PublicKeyDILITHIUM4{pk: &pk}, err
}

// ToPrivateKey implements the Factory interface
func (*FactoryDILITHIUM4) ToPrivateKey(b []byte) (PrivateKey, error) {
	var sk mode4.PrivateKey
	err := sk.UnmarshalBinary(b)
	return &PrivateKeyDILITHIUM4{sk: &sk}, err
}

// NewKeyFromSeed exposes mode4.NewKeyFromSeed
func (*FactoryDILITHIUM4) NewKeyFromSeed(b []byte) (PublicKey, PrivateKey) {
	var seed [DILITHIUM4SeedSize]byte
	copy(seed[:], b)
	pk, sk := mode4.NewKeyFromSeed(&seed)
	return &PublicKeyDILITHIUM4{pk: pk}, &PrivateKeyDILITHIUM4{sk: sk}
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
func (k *PublicKeyDILITHIUM4) Address() ids.ShortID {
	if k.addr.IsZero() {
		addr, err := ids.ToShortID(hashing.PubkeyBytesToAddress(k.Bytes()))
		if err != nil {
			panic(err)
		}
		k.addr = addr
	}
	return k.addr
}

// Bytes implements the PublicKey interface
func (k *PublicKeyDILITHIUM4) Bytes() []byte {
	if k.bytes == nil {
		k.bytes = k.pk.Bytes()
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
		k.pk = &PublicKeyDILITHIUM4{pk: k.sk.Public().(*mode4.PublicKey)}
	}
	return k.pk
}

// Sign implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) Sign(msg []byte) ([]byte, error) {
	return k.SignHash(hashing.ComputeHash256(msg))
}

// SignHash implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) SignHash(hash []byte) ([]byte, error) {
	return k.sk.Sign(rand.Reader, hash, crypto.Hash(0))
}

// Bytes implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM4) Bytes() []byte {
	if k.bytes == nil {
		k.bytes = k.sk.Bytes()
	}
	return k.bytes
}
