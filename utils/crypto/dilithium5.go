// (c) 2019-2021, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package crypto

import (
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/hashing"
	"github.com/cloudflare/circl/sign/dilithium/mode5"
)

const (
	// DILITHIUM5SigLen is the number of bytes in a dilithium_5 signature
	DILITHIUM5SigLen = mode5.SignatureSize // 4595

	// DILITHIUM5PKeyLen is the number of bytes in a dilithium_5 public key
	DILITHIUM5PKeyLen = mode5.PublicKeySize // 2592

	// DILITHIUM5SeedSize is the number of bytes in a dilithium_5 seed
	DILITHIUM5SeedSize = mode5.SeedSize // 32
)

type FactoryDILITHIUM5 struct{}

// NewPrivateKey implements the Factory interface
func (*FactoryDILITHIUM5) NewPrivateKey() (PrivateKey, error) {
	_, sk, err := mode5.GenerateKey(nil)
	return &PrivateKeyDILITHIUM5{sk: sk}, err
}

// ToPublicKey implements the Factory interface
func (*FactoryDILITHIUM5) ToPublicKey(b []byte) (PublicKey, error) {
	var pk mode5.PublicKey
	err := pk.UnmarshalBinary(b)
	return &PublicKeyDILITHIUM5{pk: &pk}, err
}

// ToPrivateKey implements the Factory interface
func (*FactoryDILITHIUM5) ToPrivateKey(b []byte) (PrivateKey, error) {
	var sk mode5.PrivateKey
	err := sk.UnmarshalBinary(b)
	return &PrivateKeyDILITHIUM5{sk: &sk}, err
}

// NewKeyFromSeed exposes mode5.NewKeyFromSeed
func (*FactoryDILITHIUM5) NewKeyFromSeed(b []byte) (PublicKey, PrivateKey) {
	var seed [DILITHIUM5SeedSize]byte
	copy(seed[:], b)
	pk, sk := mode5.NewKeyFromSeed(&seed)
	return &PublicKeyDILITHIUM5{pk: pk}, &PrivateKeyDILITHIUM5{sk: sk}
}

type PublicKeyDILITHIUM5 struct {
	pk    *mode5.PublicKey
	addr  ids.ShortID
	bytes []byte
}

// Verify implements the PublicKey interface
func (k *PublicKeyDILITHIUM5) Verify(msg, sig []byte) bool {
	return k.VerifyHash(hashing.ComputeHash256(msg), sig)
}

// VerifyHash implements the PublicKey interface
func (k *PublicKeyDILITHIUM5) VerifyHash(hash, sig []byte) bool {
	return mode5.Verify(k.pk, hash, sig)
}

// Address implements the PublicKey interface
func (k *PublicKeyDILITHIUM5) Address() ids.ShortID {
	if k.addr == ids.ShortEmpty {
		addr, err := ids.ToShortID(hashing.PubkeyBytesToAddress(k.Bytes()))
		if err != nil {
			panic(err)
		}
		k.addr = addr
	}
	return k.addr
}

// Bytes implements the PublicKey interface
func (k *PublicKeyDILITHIUM5) Bytes() []byte {
	if k.bytes == nil {
		k.bytes = k.pk.Bytes()
	}
	return k.bytes
}

type PrivateKeyDILITHIUM5 struct {
	sk    *mode5.PrivateKey
	pk    *PublicKeyDILITHIUM5
	bytes []byte
}

// PublicKey implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM5) PublicKey() PublicKey {
	if k.pk == nil {
		k.pk = &PublicKeyDILITHIUM5{pk: k.sk.Public().(*mode5.PublicKey)}
	}
	return k.pk
}

// Sign implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM5) Sign(msg []byte) ([]byte, error) {
	return k.SignHash(hashing.ComputeHash256(msg))
}

// SignHash implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM5) SignHash(hash []byte) ([]byte, error) {
	var sig [DILITHIUM5SigLen]byte
	mode5.SignTo(k.sk, hash, sig[:])
	return sig[:], nil
}

// Bytes implements the PrivateKey interface
func (k *PrivateKeyDILITHIUM5) Bytes() []byte {
	if k.bytes == nil {
		k.bytes = k.sk.Bytes()
	}
	return k.bytes
}
