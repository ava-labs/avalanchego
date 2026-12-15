// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"fmt"

	"github.com/ava-labs/avalanchego/graft/simplex/common"
	"github.com/ava-labs/avalanchego/graft/simplex/wire"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/proto/pb/p2p"
)

func newBlockProposal(
	chainID ids.ID,
	msg *common.VerifiedBlockMessage,
) (*p2p.Simplex, error) {
	vote := msg.Vote
	sig, err := signatureToP2P(vote.Signature)
	if err != nil {
		return nil, err
	}

	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_BlockProposal{
			BlockProposal: &p2p.BlockProposal{
				Block: msg.VerifiedBlock.Bytes(),
				Vote: &p2p.Vote{
					BlockHeader: blockHeaderToP2P(vote.Vote.BlockHeader),
					Signature:   sig,
				},
			},
		},
	}, nil
}

func newVote(
	chainID ids.ID,
	vote *common.Vote,
) (*p2p.Simplex, error) {
	sig, err := signatureToP2P(vote.Signature)
	if err != nil {
		return nil, err
	}

	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_Vote{
			Vote: &p2p.Vote{
				BlockHeader: blockHeaderToP2P(vote.Vote.BlockHeader),
				Signature:   sig,
			},
		},
	}, nil
}

func newEmptyVote(
	chainID ids.ID,
	emptyVote *common.EmptyVote,
) (*p2p.Simplex, error) {
	sig, err := signatureToP2P(emptyVote.Signature)
	if err != nil {
		return nil, err
	}

	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_EmptyVote{
			EmptyVote: &p2p.EmptyVote{
				Metadata:  emptyVoteMetadataToP2P(emptyVote.Vote.EmptyVoteMetadata),
				Signature: sig,
			},
		},
	}, nil
}

func newFinalizeVote(
	chainID ids.ID,
	finalizeVote *common.FinalizeVote,
) (*p2p.Simplex, error) {
	sig, err := signatureToP2P(finalizeVote.Signature)
	if err != nil {
		return nil, err
	}

	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_FinalizeVote{
			FinalizeVote: &p2p.Vote{
				BlockHeader: blockHeaderToP2P(finalizeVote.Finalization.BlockHeader),
				Signature:   sig,
			},
		},
	}, nil
}

// signatureToP2P converts a signature to its p2p form.
// It fails if the signer cannot be represented as an avalanchego node ID.
func signatureToP2P(sig common.Signature) (*p2p.Signature, error) {
	signer, err := sig.Signer.ToAvalancheID()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidSigner, err)
	}

	return &p2p.Signature{
		Signer: signer[:],
		Value:  sig.Value,
	}, nil
}

func newNotarization(
	chainID ids.ID,
	notarization *common.Notarization,
) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_Notarization{
			Notarization: &p2p.QuorumCertificate{
				BlockHeader:       blockHeaderToP2P(notarization.Vote.BlockHeader),
				QuorumCertificate: notarization.QC.Bytes(),
			},
		},
	}
}

func newEmptyNotarization(
	chainID ids.ID,
	emptyNotarization *common.EmptyNotarization,
) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_EmptyNotarization{
			EmptyNotarization: &p2p.EmptyNotarization{
				Metadata:          emptyVoteMetadataToP2P(emptyNotarization.Vote.EmptyVoteMetadata),
				QuorumCertificate: emptyNotarization.QC.Bytes(),
			},
		},
	}
}

func newFinalization(
	chainID ids.ID,
	finalization *common.Finalization,
) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_Finalization{
			Finalization: &p2p.QuorumCertificate{
				BlockHeader:       blockHeaderToP2P(finalization.Finalization.BlockHeader),
				QuorumCertificate: finalization.QC.Bytes(),
			},
		},
	}
}

func newReplicationRequest(
	chainID ids.ID,
	replicationRequest *wire.ReplicationRequest,
) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_ReplicationRequest{
			ReplicationRequest: &p2p.ReplicationRequest{
				Seqs:               replicationRequest.Seqs,
				LatestRound:        replicationRequest.LatestRound,
				Rounds:             replicationRequest.Rounds,
				LatestFinalizedSeq: replicationRequest.LatestFinalizedSeq,
			},
		},
	}
}

func newReplicationResponse(
	chainID ids.ID,
	replicationResponse *common.VerifiedReplicationResponse,
) *p2p.Simplex {
	data := replicationResponse.Data

	// quorumRoundToP2P returns nil for the genesis finalization, which has no
	// QC and therefore can't be sent. Such rounds are omitted from the response.
	qrs := make([]*p2p.QuorumRound, 0, len(data))
	for _, qr := range data {
		p2pQR := quorumRoundToP2P(&qr)
		if p2pQR == nil {
			continue
		}
		qrs = append(qrs, p2pQR)
	}

	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_ReplicationResponse{
			ReplicationResponse: &p2p.ReplicationResponse{
				Data:        qrs,
				LatestRound: maybeQuorumRoundToP2P(replicationResponse.LatestRound),
				LatestSeq:   maybeQuorumRoundToP2P(replicationResponse.LatestFinalizedSeq),
			},
		},
	}
}

// maybeQuorumRoundToP2P is like quorumRoundToP2P, but returns nil if [qr] is
// nil.
func maybeQuorumRoundToP2P(qr *common.VerifiedQuorumRound) *p2p.QuorumRound {
	if qr == nil {
		return nil
	}
	return quorumRoundToP2P(qr)
}

func newBlockDigestRequest(
	chainID ids.ID,
	blockDigestRequest *wire.BlockDigestRequest,
) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_BlockDigestRequest{
			BlockDigestRequest: &p2p.BlockDigestRequest{
				Seq:    blockDigestRequest.Seq,
				Digest: blockDigestRequest.Digest[:],
			},
		},
	}
}

func newAuxiliaryInfo(
	chainID ids.ID,
	auxInfo *wire.AuxiliaryInfo,
) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_AuxiliaryInfo{
			AuxiliaryInfo: &p2p.AuxiliaryInfo{
				Epoch:   auxInfo.Epoch,
				Version: uint32(auxInfo.Version),
				Data:    auxInfo.Data,
			},
		},
	}
}

func newEpochTransitionApproval(
	chainID ids.ID,
	approval *common.ValidatorSetApproval,
) (*p2p.Simplex, error) {
	nodeID, err := approval.NodeID.ToAvalancheID()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidSigner, err)
	}

	return &p2p.Simplex{
		ChainId: chainID[:],
		Message: &p2p.Simplex_EpochTransitionApproval{
			EpochTransitionApproval: &p2p.ValidatorSetApproval{
				NodeId:        nodeID[:],
				AuxInfoDigest: approval.AuxInfoDigest[:],
				PChainHeight:  approval.PChainHeight,
				Signature:     approval.Signature,
			},
		},
	}, nil
}

func blockHeaderToP2P(bh wire.BlockHeader) *p2p.BlockHeader {
	return &p2p.BlockHeader{
		Metadata: protocolMetadataToP2P(bh.ProtocolMetadata),
		Digest:   bh.Digest[:],
	}
}

func protocolMetadataToP2P(md wire.ProtocolMetadata) *p2p.ProtocolMetadata {
	return &p2p.ProtocolMetadata{
		Version: uint32(md.Version),
		Epoch:   md.Epoch,
		Round:   md.Round,
		Seq:     md.Seq,
		Prev:    md.Prev[:],
	}
}

func quorumRoundToP2P(qr *common.VerifiedQuorumRound) *p2p.QuorumRound {
	p2pQR := &p2p.QuorumRound{}

	if qr.VerifiedBlock != nil {
		bytes := qr.VerifiedBlock.Bytes()

		p2pQR.Block = bytes
	}
	if qr.Notarization != nil {
		p2pQR.Notarization = &p2p.QuorumCertificate{
			BlockHeader:       blockHeaderToP2P(qr.Notarization.Vote.BlockHeader),
			QuorumCertificate: qr.Notarization.QC.Bytes(),
		}
	}
	if qr.Finalization != nil {
		// This can only happen if the finalization of the genesis block is being sent
		if qr.Finalization.QC == nil {
			return nil
		}
		p2pQR.Finalization = &p2p.QuorumCertificate{
			BlockHeader:       blockHeaderToP2P(qr.Finalization.Finalization.BlockHeader),
			QuorumCertificate: qr.Finalization.QC.Bytes(),
		}
	}
	if qr.EmptyNotarization != nil {
		p2pQR.EmptyNotarization = &p2p.EmptyNotarization{
			Metadata:          emptyVoteMetadataToP2P(qr.EmptyNotarization.Vote.EmptyVoteMetadata),
			QuorumCertificate: qr.EmptyNotarization.QC.Bytes(),
		}
	}
	return p2pQR
}

func emptyVoteMetadataToP2P(ev wire.EmptyVoteMetadata) *p2p.EmptyVoteMetadata {
	return &p2p.EmptyVoteMetadata{
		Epoch: ev.Epoch,
		Round: ev.Round,
	}
}
