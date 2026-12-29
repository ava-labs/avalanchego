// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package dilithium5

import (
	"errors"

	"github.com/cloudflare/circl/sign/dilithium/mode5"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/hashing"
)

const (
	// SignatureLen is the number of bytes in a dilithium5 signature
	SignatureLen = mode5.SignatureSize

	// PublicKeyLen is the number of bytes in a dilithium5 public key
	PublicKeyLen = mode5.PublicKeySize

	// PrivateKeyLen is the number of bytes in a dilithium5 private key
	PrivateKeyLen = mode5.PrivateKeySize

	// SeedLen is the number of bytes in a dilithium5 seed
	SeedLen = mode5.SeedSize
)

var (
	errInvalidPublicKeyLength  = errors.New("invalid public key length")
	errInvalidPrivateKeyLength = errors.New("invalid private key length")
	errInvalidSeedLength       = errors.New("invalid seed length")
)

func NewPrivateKey() (*PrivateKey, error) {
	_, sk, err := mode5.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	return newPrivateKey(sk), nil
}

// NewPrivateKeyFromSeed deterministically derives a private key from [seed].
func NewPrivateKeyFromSeed(seed []byte) (*PrivateKey, error) {
	if len(seed) != SeedLen {
		return nil, errInvalidSeedLength
	}

	_, sk := mode5.NewKeyFromSeed((*[SeedLen]byte)(seed))
	return newPrivateKey(sk), nil
}

func ToPublicKey(b []byte) (*PublicKey, error) {
	if len(b) != PublicKeyLen {
		return nil, errInvalidPublicKeyLength
	}

	pk := &mode5.PublicKey{}
	if err := pk.UnmarshalBinary(b); err != nil {
		return nil, err
	}
	return &PublicKey{pk: pk}, nil
}

func ToPrivateKey(b []byte) (*PrivateKey, error) {
	if len(b) != PrivateKeyLen {
		return nil, errInvalidPrivateKeyLength
	}

	sk := &mode5.PrivateKey{}
	if err := sk.UnmarshalBinary(b); err != nil {
		return nil, err
	}
	return newPrivateKey(sk), nil
}

type PublicKey struct {
	pk    *mode5.PublicKey
	addr  ids.ShortID
	bytes []byte
}

func (k *PublicKey) Verify(msg, sig []byte) bool {
	return k.VerifyHash(hashing.ComputeHash256(msg), sig)
}

func (k *PublicKey) VerifyHash(hash, sig []byte) bool {
	return mode5.Verify(k.pk, hash, sig)
}

func (k *PublicKey) Address() ids.ShortID {
	if k.addr == ids.ShortEmpty {
		addr, err := ids.ToShortID(hashing.PubkeyBytesToAddress(k.Bytes()))
		if err != nil {
			panic(err)
		}
		k.addr = addr
	}
	return k.addr
}

func (k *PublicKey) Bytes() []byte {
	if k.bytes == nil {
		k.bytes = k.pk.Bytes()
	}
	return k.bytes
}

type PrivateKey struct {
	sk    *mode5.PrivateKey
	pk    *PublicKey
	bytes []byte
}

func newPrivateKey(sk *mode5.PrivateKey) *PrivateKey {
	return &PrivateKey{
		sk: sk,
		pk: &PublicKey{pk: sk.Public().(*mode5.PublicKey)},
	}
}

func (k *PrivateKey) PublicKey() *PublicKey {
	return k.pk
}

func (k *PrivateKey) Sign(msg []byte) ([]byte, error) {
	return k.SignHash(hashing.ComputeHash256(msg))
}

func (k *PrivateKey) SignHash(hash []byte) ([]byte, error) {
	sig := make([]byte, SignatureLen)
	mode5.SignTo(k.sk, hash, sig)
	return sig, nil
}

func (k *PrivateKey) Bytes() []byte {
	if k.bytes == nil {
		k.bytes = k.sk.Bytes()
	}
	return k.bytes
}
