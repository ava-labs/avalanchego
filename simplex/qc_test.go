// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"cmp"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
)

// TestQCDuplicateSigners tests that signatures from the same signer are
// not double counted when aggregating, so the resulting QC does not form a quorum.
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
	validators := testValidators(configs[0])
	qc, err := newTestSignatureAggregator(configs[0]).Aggregate(validators, signatures)
	require.NoError(t, err)
	require.Len(t, qc.Signers(), 1)
	require.ErrorIs(t, qc.Verify(msg, validators), errUnexpectedSigners)
}

func TestQCDeserializerInvalidBytes(t *testing.T) {
	config := newEngineConfig(t, 2)

	deserializer := newTestQCDeserializer(config)
	nodeIDs := testValidators(config).NodeIDs()

	sig, keyType, err := config.Sign([]byte("message2Sign"))
	require.NoError(t, err)

	signedBy := func(signer common.NodeID) canotoQCSignature {
		return canotoQCSignature{
			SignerShortID: signer.ShortID,
			SignerLongID:  signer.LongID,
			Signature:     EncodedSignature{Type: keyType, Bytes: sig},
		}
	}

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
			name: "duplicate signer",
			input: (&canotoQC{
				Signatures: []canotoQCSignature{signedBy(nodeIDs[0]), signedBy(nodeIDs[0])},
			}).MarshalCanoto(),
			err: errSignersNotIncreasing,
		},
		{
			name: "signers out of order",
			input: (&canotoQC{
				Signatures: []canotoQCSignature{signedBy(nodeIDs[1]), signedBy(nodeIDs[0])},
			}).MarshalCanoto(),
			err: errSignersNotIncreasing,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := deserializer.DeserializeQuorumCertificate(tt.input)
			require.ErrorIs(t, err, tt.err)
		})
	}
}

func TestSignatureAggregation(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	msg := []byte("test message")

	tests := []struct {
		name              string
		signers           []common.Signature
		expectError       error
		expectVerifyError error
	}{
		{
			name: "invalid signature bytes",
			signers: []common.Signature{
				{Signer: common.NodeIDFromAvalancheID(configs[0].Ctx.NodeID), Value: []byte("invalid signature")},
				{Signer: common.NodeIDFromAvalancheID(configs[1].Ctx.NodeID), Value: []byte("another invalid signature")},
				{Signer: common.NodeIDFromAvalancheID(configs[2].Ctx.NodeID), Value: []byte("another invalid signature")},
			},
			expectError: errFailedToParseSignature,
		},
		{
			name: "excess signatures",
			signers: func() []common.Signature {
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
			signers: func() []common.Signature {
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
			// Aggregation does not check for a quorum, but verification does.
			expectVerifyError: errUnexpectedSigners,
		},
		{
			name: "not in membership set",
			signers: func() []common.Signature {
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
			validators := testValidators(configs[0])
			signatureAggregator := newTestSignatureAggregator(configs[0])
			qc, err := signatureAggregator.Aggregate(validators, tt.signers)
			require.ErrorIs(t, err, tt.expectError)

			// verify the quorum certificate
			if tt.expectError == nil {
				// every distinct signature is included, there is no truncation to a quorum
				require.Len(t, qc.Signers(), len(tt.signers))
				require.ErrorIs(t, qc.Verify(msg, validators), tt.expectVerifyError)
				if tt.expectVerifyError != nil {
					return
				}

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

	validators := testValidators(configs[0])
	qc, err := newTestSignatureAggregator(configs[0]).Aggregate(validators, sigs)
	require.NoError(t, err)


	// Verify with original message should succeed
	require.NoError(t, qc.Verify(originalMsg, validators))

	// Verify with wrong message should fail
	err = qc.Verify(wrongMsg, validators)
	require.ErrorIs(t, err, errSignatureVerificationFailed)
}

func TestQCVerify(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	msg := []byte("msg")
	validators := testValidators(configs[0])
	deserializer := newTestQCDeserializer(configs[0])

	// The QC built over every validator lists them in the same order as [validators],
	// since both are sorted by node ID.
	var fullQC canotoQC
	require.NoError(t, fullQC.UnmarshalCanoto(buildQCWithBytes(t, configs, msg)))
	sigs := make([]EncodedSignature, len(fullQC.Signatures))
	for i, signature := range fullQC.Signatures {
		sigs[i] = signature.Signature
	}

	heavy := func(nodes common.Nodes, _ []EncodedSignature) { nodes[3].Weight = 97 }

	for _, tt := range []struct {
		name     string
		signers  []int // indices into validators
		sigs     []int // indices into sigs, defaults to signers
		numNodes int   // nodes to verify against, defaults to all
		modify   func(nodes common.Nodes, sigs []EncodedSignature)
		err      error
	}{
		{name: "valid", signers: []int{0, 1, 2}},
		{name: "below quorum", signers: []int{0, 1}, err: errUnexpectedSigners},
		{name: "heavy signer reaches quorum alone", signers: []int{3}, modify: heavy},
		{name: "light signers below weighted quorum", signers: []int{0, 1, 2}, modify: heavy, err: errUnexpectedSigners},
		{name: "one invalid signature", signers: []int{0, 1, 2}, sigs: []int{0, 0, 2}, err: errSignatureVerificationFailed},
		{name: "signer outside of the validator set", signers: []int{0, 1, 2}, numNodes: 2, err: errSignerNotFound},
		{
			name:    "invalid public key",
			signers: []int{0, 1, 2},
			modify:  func(nodes common.Nodes, _ []EncodedSignature) { nodes[0].PK = []byte{1, 2, 3} },
			err:     errInvalidPK,
		},
		{
			name:    "signature type does not match key type",
			signers: []int{0, 1, 2},
			modify:  func(_ common.Nodes, sigs []EncodedSignature) { sigs[0].Type = 99 },
			err:     errInvalidSignature,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			nodes := slices.Clone(validators[:cmp.Or(tt.numNodes, len(validators))])
			if tt.sigs == nil {
				tt.sigs = tt.signers
			}
			signerSigs := make([]EncodedSignature, len(tt.sigs))
			for i, sigIndex := range tt.sigs {
				signerSigs[i] = sigs[sigIndex]
			}
			if tt.modify != nil {
				tt.modify(nodes, signerSigs)
			}

			var qcSigs []canotoQCSignature
			for i, signerIndex := range tt.signers {
				signer := validators[signerIndex].Id
				qcSigs = append(qcSigs, canotoQCSignature{
					SignerShortID: signer.ShortID,
					SignerLongID:  signer.LongID,
					Signature:     signerSigs[i],
				})
			}

			qcBytes := (&canotoQC{Signatures: qcSigs}).MarshalCanoto()
			qc, err := deserializer.DeserializeQuorumCertificate(qcBytes)
			require.NoError(t, err)
			require.ErrorIs(t, qc.Verify(msg, nodes), tt.err)
		})
	}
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
