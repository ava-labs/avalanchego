// Copyright (C) 2019-2025, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/common"
)

// TODO: remove. Placeholder implementations that accept everything.
var (
	_ simplex.CryptoOps          = (*tmpCryptoOps)(nil)
	_ common.SignatureAggregator = (*tmpSignatureAggregator)(nil)
	_ common.QuorumCertificate   = (*tmpQC)(nil)
)

type tmpCryptoOps struct{}

func (*tmpCryptoOps) Sign([]byte) (common.SignatureBytes, error) {
	return nil, nil
}

func (*tmpCryptoOps) AggregateKeys(...common.PublicKeyBytes) (common.PublicKeyBytes, error) {
	return nil, nil
}

func (*tmpCryptoOps) VerifySignature([]byte, common.SignatureBytes, common.PublicKeyBytes) error {
	return nil
}

func (*tmpCryptoOps) CreateSignatureAggregator([]common.Node) common.SignatureAggregator {
	return &tmpSignatureAggregator{}
}

func (*tmpCryptoOps) DeserializeQuorumCertificate(bytes []byte) (common.QuorumCertificate, error) {
	return &tmpQC{bytes: bytes}, nil
}

type tmpSignatureAggregator struct{}

func (*tmpSignatureAggregator) Aggregate(sigs []common.Signature) (common.QuorumCertificate, error) {
	signers := make([]common.NodeID, 0, len(sigs))
	for _, sig := range sigs {
		signers = append(signers, sig.Signer)
	}
	// The bytes must be non-nil, since a QC without bytes is rejected when it is received.
	return &tmpQC{signers: signers, bytes: []byte("tmpQC")}, nil
}

func (*tmpSignatureAggregator) AppendSignatures(common.SignatureBytes, ...common.SignatureBytes) (common.SignatureBytes, error) {
	return nil, nil
}

func (*tmpSignatureAggregator) IsQuorum([]common.NodeID) bool {
	return true
}

func (*tmpSignatureAggregator) AboveByzantineThreshold([]common.NodeID) bool {
	return true
}

// tmpQC keeps the bytes it was deserialized from, so it re-encodes to the same bytes.
type tmpQC struct {
	signers []common.NodeID
	bytes   []byte
}

func (qc *tmpQC) Signers() []common.NodeID {
	return qc.signers
}

func (*tmpQC) Verify([]byte, common.Nodes) error {
	return nil
}

func (qc *tmpQC) Bytes() []byte {
	return qc.bytes
}

func (qc *tmpQC) Size() int {
	return len(qc.bytes)
}
