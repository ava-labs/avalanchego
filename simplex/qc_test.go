// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"slices"
	"testing"

	"github.com/StephenButtolph/canoto"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/crypto/bls/signer/localsigner"

	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	blst "github.com/supranational/blst/bindings/go"
)

// TestQCDuplicateSigners tests that signatures from the same signer are
// not double counted when aggregating.
func TestQCDuplicateSigners(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	quorum := common.Quorum(len(configs))
	msg := []byte("Begin at the beginning, and go on till you come to the end: then stop")

	signer, verifier, err := NewAuth(configs[0])
	require.NoError(t, err)
	sig, err := signer.Sign(msg)
	require.NoError(t, err)
	require.NoError(t, verifier.VerifySignature(msg, sig, configs[0].Params.InitialValidators[0].PublicKey))

	signatures := make([]common.Signature, 0, quorum)
	for range quorum {
		signatures = append(signatures, common.Signature{
			Signer: common.NodeIDFromAvalancheID(configs[0].Ctx.NodeID),
			Value:  sig,
		})
	}

	// A single signer repeated quorum times is still a single signer.
	_, err = newTestSignatureAggregator(configs[0]).Aggregate(signatures, testValidators(configs[0]))
	require.ErrorIs(t, err, errUnexpectedSigners)
}

func TestQCDeserializerInvalidBytes(t *testing.T) {
	config := newEngineConfig(t, 2)

	deserializer := newTestQCDeserializer(config)

	tests := []struct {
		name  string
		input []byte
		err   error
	}{
		{
			name:  "qc bytes too short",
			input: make([]byte, 10),
			err:   errFailedToParseQC,
		},
		{
			// Each empty signature takes only 2 bytes, but expands to a full signature in memory.
			name:  "too many empty signatures",
			input: bytes.Repeat([]byte{0x0a, 0x00}, 1<<20),
			err:   canoto.ErrMemoryLimitExceeded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := deserializer.DeserializeQuorumCertificate(tt.input)
			require.ErrorIs(t, err, tt.err)
		})
	}
}

// TestCanotoQCMaxMemoryAmplification tests that the memory limit for parsing a QC admits the shortest signature,
// which is the one that takes the most memory relative to its serialized size.
func TestCanotoQCMaxMemoryAmplification(t *testing.T) {
	nodeID := common.NodeIDFromAvalancheID(ids.GenerateTestNodeID())
	qcBytes := (&canotoQC{
		Signatures: []metadata.EncodedSignature{
			{
				NodeID: metadata.NewEncodedNodeID(nodeID),
				EncodedCryptoMaterial: metadata.EncodedCryptoMaterial{
					Type:  metadata.KeyTypeBLS,
					Bytes: []byte{1},
				},
			},
		},
	}).MarshalCanoto()

	var qc canotoQC
	result, err := qc.UnmarshalCanotoFrom(canoto.Reader{
		B:               qcBytes,
		MemoryRemaining: canoto.DefaultMemoryLimit,
		DepthLimit:      canoto.DefaultDepthLimit,
	})
	require.NoError(t, err)

	memoryUsed := canoto.DefaultMemoryLimit - result.MemoryRemaining
	memoryLimit := canotoQCMaxMemoryAmplification * uint64(len(qcBytes))
	require.LessOrEqual(t, memoryUsed, memoryLimit)
}

func TestSignatureAggregation(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	msg := []byte("test message")

	validSigs := make([]common.Signature, 0, len(configs))
	for _, config := range configs {
		signer, _, err := NewAuth(config)
		require.NoError(t, err)
		sig, err := signer.Sign(msg)
		require.NoError(t, err)
		validSigs = append(validSigs, common.Signature{Signer: common.NodeIDFromAvalancheID(config.Ctx.NodeID), Value: sig})
	}

	tests := []struct {
		name        string
		signatures  []common.Signature
		expectError error
	}{
		{
			name: "invalid signature bytes",
			signatures: []common.Signature{
				{Signer: common.NodeIDFromAvalancheID(configs[0].Ctx.NodeID), Value: []byte("invalid signature")},
				{Signer: common.NodeIDFromAvalancheID(configs[1].Ctx.NodeID), Value: []byte("another invalid signature")},
				{Signer: common.NodeIDFromAvalancheID(configs[2].Ctx.NodeID), Value: []byte("another invalid signature")},
			},
			expectError: errFailedToParseSignature,
		},
		{
			// An empty input decodes into a zero valued signature without an error.
			name: "empty signature",
			signatures: []common.Signature{
				validSigs[0],
				validSigs[1],
				{Signer: validSigs[2].Signer, Value: nil},
			},
			expectError: errFailedToParseSignature,
		},
		{
			name: "undefined signature type",
			signatures: []common.Signature{
				validSigs[0],
				validSigs[1],
				{
					Signer: validSigs[2].Signer,
					Value: (&metadata.EncodedSignature{
						EncodedCryptoMaterial: metadata.EncodedCryptoMaterial{
							Type:  metadata.KeyTypeUndefined,
							Bytes: []byte{1},
						},
					}).MarshalCanoto(),
				},
			},
			expectError: errFailedToParseSignature,
		},
		{
			name: "signature without bytes",
			signatures: []common.Signature{
				validSigs[0],
				validSigs[1],
				{
					Signer: validSigs[2].Signer,
					Value: (&metadata.EncodedSignature{
						EncodedCryptoMaterial: metadata.EncodedCryptoMaterial{
							Type: metadata.KeyTypeBLS,
						},
					}).MarshalCanoto(),
				},
			},
			expectError: errFailedToParseSignature,
		},
		{
			name: "excess signatures",
			signatures: func() []common.Signature {
				sigs := make([]common.Signature, 0, 4)
				for _, config := range configs {
					signer, _, err := NewAuth(config)
					require.NoError(t, err)
					sig, err := signer.Sign(msg)
					require.NoError(t, err)
					sigs = append(sigs, common.Signature{Signer: common.NodeIDFromAvalancheID(config.Ctx.NodeID), Value: sig})
				}
				return sigs
			}(),
			expectError: nil,
		},
		{
			name: "insufficient signatures",
			signatures: func() []common.Signature {
				sigs := make([]common.Signature, 0, 2)
				for i, config := range configs {
					signer, _, err := NewAuth(config)
					require.NoError(t, err)
					if i < 2 {
						sig, err := signer.Sign(msg)
						require.NoError(t, err)
						sigs = append(sigs, common.Signature{Signer: common.NodeIDFromAvalancheID(config.Ctx.NodeID), Value: sig})
					}
				}
				return sigs
			}(),
			expectError: errUnexpectedSigners,
		},
		{
			name: "not in membership set",
			signatures: func() []common.Signature {
				sigs := make([]common.Signature, 0, 4)
				for i, config := range configs {
					signer, _, err := NewAuth(config)
					require.NoError(t, err)
					if i < 3 {
						sig, err := signer.Sign(msg)
						require.NoError(t, err)
						sigs = append(sigs, common.Signature{Signer: common.NodeIDFromAvalancheID(config.Ctx.NodeID), Value: sig})
					}
				}

				// add a signature from a node not in the membership set
				newConfig := newNetworkConfigs(t, 4)
				signer, _, err := NewAuth(newConfig[0])
				require.NoError(t, err)
				sig, err := signer.Sign(msg)
				require.NoError(t, err)
				sigs = append(sigs, common.Signature{Signer: common.NodeIDFromAvalancheID(newConfig[0].Ctx.NodeID), Value: sig})

				return sigs
			}(),
			expectError: errSignerNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			signatureAggregator := newTestSignatureAggregator(configs[0])
			qc, err := signatureAggregator.Aggregate(tt.signatures, testValidators(configs[0]))
			require.ErrorIs(t, err, tt.expectError)

			// verify the quorum certificate
			if tt.expectError == nil {
				// every distinct signature is included, there is no truncation to a quorum
				require.Len(t, qc.Signers(), len(tt.signatures))
				validators := testValidators(configs[0])
				require.NoError(t, qc.Verify(msg, validators))

				d := newTestQCDeserializer(configs[0])
				// try to deserialize the quorum certificate
				deserializedQC, err := d.DeserializeQuorumCertificate(qc.Bytes())
				require.NoError(t, err)

				require.Equal(t, qc.Signers(), deserializedQC.Signers())
				require.Equal(t, qc.Bytes(), deserializedQC.Bytes())
				require.Len(t, qc.Bytes(), qc.Size())
				require.NoError(t, deserializedQC.Verify(msg, validators))
			}
		})
	}
}

// TestSignatureAggregationWeighted tests that the aggregator computes the quorum
// by the weight of the signers and not by their number.
func TestSignatureAggregationWeighted(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	msg := []byte("test message")

	// The total weight is 100, so the quorum is 67.
	heavyNode := common.NodeIDFromAvalancheID(configs[3].Ctx.NodeID)
	validators := testValidators(configs[0])
	for i := range validators {
		if validators[i].Id == heavyNode {
			validators[i].Weight = 97
		}
	}

	tests := []struct {
		name        string
		signers     []*Config
		expectError error
	}{
		{
			name:    "heavy node alone is a quorum",
			signers: configs[3:],
		},
		{
			name:        "all light nodes are not a quorum",
			signers:     configs[:3],
			expectError: errUnexpectedSigners,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sigs := make([]common.Signature, 0, len(tt.signers))
			for _, config := range tt.signers {
				signer, _, err := NewAuth(config)
				require.NoError(t, err)
				sig, err := signer.Sign(msg)
				require.NoError(t, err)
				sigs = append(sigs, common.Signature{Signer: common.NodeIDFromAvalancheID(config.Ctx.NodeID), Value: sig})
			}

			qc, err := newTestSignatureAggregator(configs[0]).Aggregate(sigs, validators)
			require.ErrorIs(t, err, tt.expectError)
			if tt.expectError != nil {
				return
			}

			require.Len(t, qc.Signers(), len(tt.signers))
			require.NoError(t, qc.Verify(msg, validators))
		})
	}
}

func TestQCVerifyWithWrongMessage(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	originalMsg := []byte("original message")
	wrongMsg := []byte("wrong message")
	sigs := make([]common.Signature, 0, len(configs))

	for i := range 3 {
		signer, _, err := NewAuth(configs[i])
		require.NoError(t, err)
		sig, err := signer.Sign(originalMsg)
		require.NoError(t, err)
		sigs = append(sigs, common.Signature{
			Signer: common.NodeIDFromAvalancheID(configs[i].Ctx.NodeID),
			Value:  sig,
		})
	}

	qc, err := newTestSignatureAggregator(configs[0]).Aggregate(sigs, testValidators(configs[0]))
	require.NoError(t, err)

	validators := testValidators(configs[0])

	// Verify with original message should succeed
	require.NoError(t, qc.Verify(originalMsg, validators))

	// Verify with wrong message should fail
	err = qc.Verify(wrongMsg, validators)
	require.ErrorIs(t, err, errSignatureVerificationFailed)
}

// TestAggregateNoValidators tests that signatures cannot be aggregated without a validator set.
func TestAggregateNoValidators(t *testing.T) {
	configs := newNetworkConfigs(t, 1)
	msg := []byte("test message")

	signer, _, err := NewAuth(configs[0])
	require.NoError(t, err)
	sig, err := signer.Sign(msg)
	require.NoError(t, err)
	signatures := []common.Signature{{Signer: common.NodeIDFromAvalancheID(configs[0].Ctx.NodeID), Value: sig}}

	signatureAggregator := newTestSignatureAggregator(configs[0])
	_, err = signatureAggregator.Aggregate(signatures, nil)
	require.ErrorIs(t, err, common.ErrorNoValidators)

	_, err = signatureAggregator.Aggregate(signatures, testValidators(configs[0]))
	require.NoError(t, err)
}

func TestQCVerify(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	msg := []byte("msg")
	validators := testValidators(configs[0])
	deserializer := newTestQCDeserializer(configs[0])

	var fullQC canotoQC
	require.NoError(t, fullQC.UnmarshalCanoto(buildQCWithBytes(t, configs, msg)))
	sigs := fullQC.Signatures

	mldsaSign, mldsaPK := newMLDSAKey(t, metadata.KeyTypeMLDSA44)
	mldsaSigBytes, err := (&Signer{chainID: configs[0].Ctx.ChainID, networkID: configs[0].Ctx.NetworkID, sign: mldsaSign}).Sign(msg)
	require.NoError(t, err)
	var mldsaSig metadata.EncodedSignature
	require.NoError(t, mldsaSig.UnmarshalCanoto(mldsaSigBytes))
	mldsaSig.NodeID = sigs[0].NodeID

	heavy := func(nodes common.Nodes, _ []metadata.EncodedSignature) { nodes[3].Weight = 97 }

	for _, tt := range []struct {
		name     string
		signers  []int
		numNodes int // nodes to verify against, defaults to all
		modify   func(nodes common.Nodes, sigs []metadata.EncodedSignature)
		err      error
	}{
		{name: "valid", signers: []int{0, 1, 2}},
		{name: "below quorum", signers: []int{0, 1}, err: errUnexpectedSigners},
		{name: "heavy signer reaches quorum alone", signers: []int{3}, modify: heavy},
		{name: "light signers below weighted quorum", signers: []int{0, 1, 2}, modify: heavy, err: errUnexpectedSigners},
		{name: "no signatures", signers: []int{}, err: errUnexpectedSigners},
		{name: "signer outside of the validator set", signers: []int{0, 1, 3}, numNodes: 3, err: errSignerNotFound},
		{name: "as many signatures as validators", signers: []int{0, 1, 2, 3}},
		{name: "more signatures than validators", signers: []int{0, 1, 2}, numNodes: 2, err: errUnexpectedSigners},
		{name: "duplicate signer counted towards quorum", signers: []int{0, 0, 1}, err: errUnexpectedSigners},
		{
			name:    "one invalid signature",
			signers: []int{0, 1, 2},
			modify:  func(_ common.Nodes, sigs []metadata.EncodedSignature) { sigs[0].Bytes = sigs[1].Bytes },
			err:     errSignatureVerificationFailed,
		},
		{
			name:    "invalid public key",
			signers: []int{0, 1, 2},
			modify:  func(nodes common.Nodes, _ []metadata.EncodedSignature) { nodes[0].PK = []byte{1, 2, 3} },
			err:     errInvalidPK,
		},
		{
			name:    "signature type does not match key type",
			signers: []int{0, 1, 2},
			modify:  func(_ common.Nodes, sigs []metadata.EncodedSignature) { sigs[0].Type = metadata.KeyTypeMLDSA44 },
			err:     errInvalidSignature,
		},
		{
			name:    "mixed BLS and ML-DSA signatures",
			signers: []int{0, 1, 2},
			modify: func(nodes common.Nodes, sigs []metadata.EncodedSignature) {
				nodes[0].PK = mldsaPK
				sigs[0] = mldsaSig
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			nodes := slices.Clone(validators[:cmp.Or(tt.numNodes, len(validators))])
			var signerSigs []metadata.EncodedSignature
			for _, i := range tt.signers {
				signerSigs = append(signerSigs, sigs[i])
			}
			if tt.modify != nil {
				tt.modify(nodes, signerSigs)
			}

			qcBytes := (&canotoQC{Signatures: signerSigs}).MarshalCanoto()
			qc, err := deserializer.DeserializeQuorumCertificate(qcBytes)
			require.NoError(t, err)
			require.ErrorIs(t, qc.Verify(msg, nodes), tt.err)
		})
	}
}

// TestQCVerifySignerCountMismatch tests that a QC is rejected if the number of signers
// it reports differs from the number of signatures it carries.
func TestQCVerifySignerCountMismatch(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	msg := []byte("msg")
	validators := testValidators(configs[0])

	var fullQC canotoQC
	require.NoError(t, fullQC.UnmarshalCanoto(buildQCWithBytes(t, configs, msg)))
	sigs := fullQC.Signatures[:3]
	signers := metadata.EncodedSignatures(fullQC.Signatures).Signers().ToNodeIDs()

	for _, tt := range []struct {
		name    string
		signers common.NodeIDs
		err     error
	}{
		{name: "matching signers", signers: signers[:3]},
		{name: "no signers", err: errUnexpectedSigners},
		{name: "fewer signers than signatures", signers: signers[:2], err: errUnexpectedSigners},
		{name: "more signers than signatures", signers: signers, err: errUnexpectedSigners},
	} {
		t.Run(tt.name, func(t *testing.T) {
			qc := newQC(configs[0].Ctx.NetworkID, configs[0].Ctx.ChainID, tt.signers, sigs)
			require.ErrorIs(t, qc.Verify(msg, validators), tt.err)
		})
	}
}

// TestVerifyAggregatedBLSSignatures tests QC.Verify when all signatures are BLS,
// in which case the signatures are aggregated and verified against the aggregated public key.
func TestVerifyAggregatedBLSSignatures(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	msg := []byte("msg")
	validators := testValidators(configs[0])
	deserializer := newTestQCDeserializer(configs[0])

	var qc, otherQC canotoQC
	require.NoError(t, qc.UnmarshalCanoto(buildQCWithBytes(t, configs, msg)))
	require.NoError(t, otherQC.UnmarshalCanoto(buildQCWithBytes(t, configs, []byte("other msg"))))

	// setPK replaces the public key of the node that produced the given signature.
	setPK := func(nodes common.Nodes, sig metadata.EncodedSignature, pk metadata.EncodedPublicKey) {
		for i := range nodes {
			if nodes[i].Id == sig.NodeID.ToNodeID() {
				nodes[i].PK = pk.MarshalCanoto()
			}
		}
	}

	for _, tt := range []struct {
		name   string
		modify func(nodes common.Nodes, sigs []metadata.EncodedSignature)
		err    error
	}{
		{
			name: "valid",
		},
		{
			name: "signature over a different message",
			modify: func(_ common.Nodes, sigs []metadata.EncodedSignature) {
				sigs[0].Bytes = otherQC.Signatures[0].Bytes
			},
			err: errSignatureVerificationFailed,
		},
		{
			name: "public key is not BLS",
			modify: func(nodes common.Nodes, sigs []metadata.EncodedSignature) {
				setPK(nodes, sigs[0], metadata.EncodedPublicKey{Type: 99, Bytes: []byte{1, 2, 3}})
			},
			err: errInvalidSignature,
		},
		{
			name: "malformed public key",
			modify: func(nodes common.Nodes, sigs []metadata.EncodedSignature) {
				setPK(nodes, sigs[0], metadata.EncodedPublicKey{Type: metadata.KeyTypeBLS, Bytes: []byte{1, 2, 3}})
			},
			err: errInvalidPK,
		},
		{
			name: "malformed signature",
			modify: func(_ common.Nodes, sigs []metadata.EncodedSignature) {
				sigs[0].Bytes = []byte{1, 2, 3}
			},
			err: errFailedToParseSignature,
		},
		{
			name: "swapped signatures",
			modify: func(_ common.Nodes, sigs []metadata.EncodedSignature) {
				sigs[0].Bytes, sigs[1].Bytes = sigs[1].Bytes, sigs[0].Bytes
			},
			err: errSignatureVerificationFailed,
		},
		{
			name: "signature is the point at infinity",
			modify: func(_ common.Nodes, sigs []metadata.EncodedSignature) {
				sigs[0].Bytes = bls.SignatureToBytes(new(bls.Signature))
			},
			err: errSignatureVerificationFailed,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			nodes := slices.Clone(validators)
			sigs := slices.Clone(qc.Signatures)
			if tt.modify != nil {
				tt.modify(nodes, sigs)
			}

			qcBytes := (&canotoQC{Signatures: sigs}).MarshalCanoto()
			qc, err := deserializer.DeserializeQuorumCertificate(qcBytes)
			require.NoError(t, err)
			require.ErrorIs(t, qc.Verify(msg, nodes), tt.err)
		})
	}
}

// TestBLSPKSigPairsAggregateVerify tests that AggregateVerify succeeds only if
// every signature is valid under the public key at the same index.
func TestBLSPKSigPairsAggregateVerify(t *testing.T) {
	const numSigners = 5
	msg := []byte("msg")

	var pks []bls.PublicKey
	var sigs, otherMsgSigs []bls.Signature
	for range numSigners {
		sk, err := localsigner.New()
		require.NoError(t, err)
		sig, err := sk.Sign(msg)
		require.NoError(t, err)
		otherMsgSig, err := sk.Sign([]byte("other msg"))
		require.NoError(t, err)

		pks = append(pks, *sk.PublicKey())
		sigs = append(sigs, *sig)
		otherMsgSigs = append(otherMsgSigs, *otherMsgSig)
	}

	add := func(a, b bls.Signature) bls.Signature {
		sum, err := bls.AggregateSignatures([]*bls.Signature{&a, &b})
		require.NoError(t, err)
		return *sum
	}

	sub := func(a, b bls.Signature) bls.Signature {
		var result blst.P2
		result.FromAffine(&a)
		return *result.Sub(&b).ToAffine()
	}

	for _, tt := range []struct {
		name   string
		modify func(pairs *BLSPKSigPairs)
		err    error
	}{
		{
			name:   "all signatures are valid",
			modify: func(*BLSPKSigPairs) {},
		},
		{
			name: "single valid signature",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.PKs, pairs.Sig = pairs.PKs[:1], pairs.Sig[:1]
			},
		},
		{
			name: "pairs in a different order",
			modify: func(pairs *BLSPKSigPairs) {
				slices.Reverse(pairs.PKs)
				slices.Reverse(pairs.Sig)
			},
		},
		{
			name: "no pairs",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.PKs, pairs.Sig = nil, nil
			},
			err: errSignatureVerificationFailed,
		},
		{
			name: "fewer signatures than public keys",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.Sig = pairs.Sig[:numSigners-1]
			},
			err: errSignatureVerificationFailed,
		},
		{
			name: "fewer public keys than signatures",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.PKs = pairs.PKs[:numSigners-1]
			},
			err: errSignatureVerificationFailed,
		},
		{
			name: "all signatures are over a different message",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.Sig = otherMsgSigs
			},
			err: errSignatureVerificationFailed,
		},
		{
			name: "last signature is over a different message",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.Sig[numSigners-1] = otherMsgSigs[numSigners-1]
			},
			err: errSignatureVerificationFailed,
		},
		{
			// The sum of the signatures is unchanged but signatures are swapped.
			name: "swapped signatures",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.Sig[0], pairs.Sig[1] = pairs.Sig[1], pairs.Sig[0]
			},
			err: errSignatureVerificationFailed,
		},
		{
			// Both signatures are invalid, but the sum of the signatures is unchanged,
			// because what is added to one is subtracted from the other.
			name: "errors that cancel out",
			modify: func(pairs *BLSPKSigPairs) {
				offset := otherMsgSigs[0]
				pairs.Sig[0] = add(pairs.Sig[0], offset)
				pairs.Sig[1] = sub(pairs.Sig[1], offset)
			},
			err: errSignatureVerificationFailed,
		},
		{
			name: "signature is the point at infinity",
			modify: func(pairs *BLSPKSigPairs) {
				pairs.Sig[0] = bls.Signature{}
			},
			err: errSignatureVerificationFailed,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pairs := &BLSPKSigPairs{PKs: slices.Clone(pks), Sig: slices.Clone(sigs)}
			tt.modify(pairs)
			require.ErrorIs(t, pairs.AggregateVerify(msg), tt.err)
		})
	}

	t.Run("signature is not in the group", func(t *testing.T) {
		// 'smallOrderPoint' is a point of order 13 which is on the curve but not in the subgroup.
		// Multiplying it by a scalar that is divisible by 13 yields the point at infinity.
		// We add it to a valid signature, which makes the signature invalid.
		// However, whenever the random scalar is divisible by 13, the added point vanishes,
		// and the result is the same as if the signature was never modified.
		// Therefore, without a subgroup check, 1 out of 13 verifications passes on average.
		// This test makes sure that signatures are checked to be in the subgroup.
		pointBytes, err := hex.DecodeString("ae074268358ced055a27ab8de3bbdeb6d0c2949685103095e491dc537fc8ee474a73ce0b2826fae8eabfb3078a910b64157573f4c77585787c2c988585c1f6afe39f5b91aacb37509b42ec71fceb51a1576fda15dac1031f8d26785d6b139784")
		require.NoError(t, err)
		smallOrderPoint := new(bls.Signature).Uncompress(pointBytes)
		require.NotNil(t, smallOrderPoint)

		// Ensure the point is of order 13: Adding it to itself 13 times yields the point at infinity.
		infinity := bls.Signature{}
		require.NotEqual(t, infinity, *smallOrderPoint)
		sum := infinity
		for range 13 {
			sum = add(sum, *smallOrderPoint)
		}
		require.Equal(t, infinity, sum)

		pairs := &BLSPKSigPairs{PKs: slices.Clone(pks), Sig: slices.Clone(sigs)}
		pairs.Sig[0] = add(pairs.Sig[0], *smallOrderPoint)
		for range 100 {
			require.ErrorIs(t, pairs.AggregateVerify(msg), errSignatureVerificationFailed)
		}
	})
}

func FuzzQCDeserializeAndVerify(f *testing.F) {
	configs := newConfigsForQC(f)
	msg := []byte("fuzz qc message")
	validators := testValidators(configs[0])
	deserializer := newTestQCDeserializer(configs[0])
	f.Add(buildQCWithBytes(f, configs, msg))

	f.Fuzz(func(t *testing.T, qcBytes []byte) {
		qc, err := deserializer.DeserializeQuorumCertificate(qcBytes)
		if err != nil {
			return
		}
		// A successfully parsed QC must re-serialize to the same bytes, so QCs are not malleable.
		require.Equal(t, qcBytes, qc.Bytes())
		_ = qc.Verify(msg, validators)
	})
}
