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

func (*tmpCryptoOps) DeserializeQuorumCertificate([]byte) (common.QuorumCertificate, error) {
	return &tmpQC{}, nil
}

type tmpSignatureAggregator struct{}

func (*tmpSignatureAggregator) Aggregate([]common.Signature) (common.QuorumCertificate, error) {
	return &tmpQC{}, nil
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

type tmpQC struct{}

func (*tmpQC) Signers() []common.NodeID {
	return nil
}

func (*tmpQC) Verify([]byte, common.Nodes) error {
	return nil
}

func (*tmpQC) Bytes() []byte {
	return nil
}

func (*tmpQC) Size() int {
	return 0
}
