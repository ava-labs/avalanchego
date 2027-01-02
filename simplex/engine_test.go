// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/graft/simplex"
	"github.com/ava-labs/avalanchego/graft/simplex/wire"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman/snowmantest"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/utils"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/version"

	simplexcommon "github.com/ava-labs/avalanchego/graft/simplex/common"
	metadata "github.com/ava-labs/avalanchego/graft/simplex/msm"
	simplexparams "github.com/ava-labs/avalanchego/snow/consensus/simplex"
)

// TestSimplexEngineHandlesSimplexMessages tests that the Simplex engine can handle
// various types of Simplex messages without errors. The contents of the messages do not have
// to be valid, as long as they can be parsed and processed by the engine.
func TestSimplexEngineHandlesSimplexMessages(t *testing.T) {
	t.Skip("TODO: re-add once the engine is wired in with the instance")
	ctx := t.Context()
	engine, configs := setupEngine(t)

	for _, msg := range allSimplexMessages(buildQCBytes(t, configs)) {
		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	}
}

// TestSimplexMessageRoundTrip tests that for every p2p message x:
//
//	encode(decode(x)) == x
//
// where decode converts a p2p message into a simplex message and encode
// converts it back.
func TestSimplexMessageRoundTrip(t *testing.T) {
	configs := createSimplexEngineConfig(t, noKeyReuse)
	// Parse the inner block into a block with the same bytes, so the block
	// re-encodes to the same bytes.
	configs[0].VM.(*wrappedVM).ParseBlockF = func(_ context.Context, bytes []byte) (snowman.Block, error) {
		return &snowmantest.Block{BytesV: bytes}, nil
	}
	engine, err := NewEngine(t.Context(), configs[0])
	require.NoError(t, err)

	chainID := ids.GenerateTestID()
	for name, msg := range allSimplexMessages(buildQCBytes(t, configs)) {
		t.Run(name, func(t *testing.T) {
			// These messages contain blocks, and the engine has no block deserializer yet.
			if msg.BlockProposal != nil || msg.ReplicationResponse != nil {
				t.Skip("TODO: re-add once the engine is wired in with the instance")
			}

			decoded, err := engine.p2pToSimplexMessage(t.Context(), msg)
			require.NoError(t, err)

			// We receive blocks, but we send verified blocks.
			encoded, err := simplexMessageToP2P(chainID, toVerifiedMessage(t, decoded))
			require.NoError(t, err)

			// The chain ID isn't part of the simplex message, so encode uses its own.
			require.Equal(t, chainID[:], encoded.ChainID)
			encoded.ChainID = msg.ChainID
			require.Equal(t, msg, encoded)
		})
	}
}

// toVerifiedMessage converts a received message into the message we would
// send, which carries verified blocks instead of blocks.
func toVerifiedMessage(t *testing.T, msg *simplexcommon.Message) *simplexcommon.Message {
	switch {
	case msg.BlockMessage != nil:
		return &simplexcommon.Message{
			VerifiedBlockMessage: &simplexcommon.VerifiedBlockMessage{
				VerifiedBlock: toVerifiedBlock(t, msg.BlockMessage.Block),
				Vote:          msg.BlockMessage.Vote,
			},
		}
	case msg.ReplicationResponse != nil:
		resp := msg.ReplicationResponse
		data := make([]simplexcommon.VerifiedQuorumRound, len(resp.Data))
		for i := range resp.Data {
			data[i] = *toVerifiedQuorumRound(t, &resp.Data[i])
		}
		return &simplexcommon.Message{
			VerifiedReplicationResponse: &simplexcommon.VerifiedReplicationResponse{
				Data:               data,
				LatestRound:        toVerifiedQuorumRound(t, resp.LatestRound),
				LatestFinalizedSeq: toVerifiedQuorumRound(t, resp.LatestSeq),
			},
		}
	default:
		return msg
	}
}

// toVerifiedQuorumRound returns nil if [qr] is nil.
func toVerifiedQuorumRound(t *testing.T, qr *simplexcommon.QuorumRound) *simplexcommon.VerifiedQuorumRound {
	if qr == nil {
		return nil
	}
	return &simplexcommon.VerifiedQuorumRound{
		VerifiedBlock:     toVerifiedBlock(t, qr.Block),
		Notarization:      qr.Notarization,
		Finalization:      qr.Finalization,
		EmptyNotarization: qr.EmptyNotarization,
	}
}

// toVerifiedBlock returns nil if [block] is nil.
func toVerifiedBlock(t *testing.T, block simplexcommon.Block) simplexcommon.VerifiedBlock {
	if block == nil {
		return nil
	}
	verifiedBlock, ok := block.(simplexcommon.VerifiedBlock)
	require.True(t, ok)
	return verifiedBlock
}

// allSimplexMessages returns a message of every simplex message type, keyed by
// the name of its [wire.Simplex] field.
func allSimplexMessages(qcBytes []byte) map[string]*wire.Simplex {
	return map[string]*wire.Simplex{
		"BlockProposal":           simplexBlockProposal,
		"Vote":                    simplexVote,
		"EmptyVote":               simplexEmptyVote,
		"FinalizeVote":            simplexFinalizeVote,
		"Notarization":            NewNotarizationMessage(qcBytes),
		"EmptyNotarization":       NewEmptyNotarizationMessage(qcBytes),
		"Finalization":            NewFinalizationMessage(qcBytes),
		"ReplicationRequest":      simplexReplicationRequest,
		"ReplicationResponse":     NewReplicationResponseMessage(qcBytes),
		"BlockDigestRequest":      simplexBlockDigestRequest,
		"AuxiliaryInfo":           simplexAuxiliaryInfo,
		"EpochTransitionApproval": simplexEpochTransitionApproval,
	}
}

func TestHealthCheck(t *testing.T) {
	t.Skip("TODO: re-add once the engine is wired in with the instance")
	vmHealthErr := errors.New("vm health error")
	vmHealthResult := map[string]interface{}{"healthy": true}

	tests := []struct {
		name        string
		vmResult    interface{}
		vmErr       error
		expectedErr error
	}{
		{
			name:        "vm healthy",
			vmResult:    vmHealthResult,
			vmErr:       nil,
			expectedErr: nil,
		},
		{
			name:        "vm unhealthy",
			vmResult:    nil,
			vmErr:       vmHealthErr,
			expectedErr: vmHealthErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			engine, _ := setupEngine(t)
			engine.vm.(*wrappedVM).VM.VM.HealthCheckF = func(context.Context) (interface{}, error) {
				return tt.vmResult, tt.vmErr
			}

			result, err := engine.HealthCheck(t.Context())
			require.ErrorIs(t, err, tt.expectedErr)

			resultMap, ok := result.(map[string]interface{})
			require.True(t, ok)
			require.Contains(t, resultMap, "consensus")
			require.Contains(t, resultMap, "vm")
			require.Equal(t, tt.vmResult, resultMap["vm"])
		})
	}
}

func TestSimplexEngineNilParameters(t *testing.T) {
	configs := newNetworkConfigs(t, 4)
	ctx := t.Context()

	config := configs[0]
	config.Params = nil
	_, err := NewEngine(ctx, config)
	require.ErrorIs(t, err, errNilSimplexParameters)
}

func TestSimplexEngineShutdown(t *testing.T) {
	t.Skip("TODO: re-add once the engine is wired in with the instance")
	engine, _ := setupEngine(t)
	require.NotPanics(t, func() {
		require.NoError(t, engine.Shutdown(t.Context()))
	})
}

func TestEngineInterfaceNoOps(t *testing.T) {
	t.Skip("TODO: re-add once the engine is wired in with the instance")
	engine, _ := setupEngine(t)
	ctx := t.Context()
	nodeID := ids.GenerateTestNodeID()
	containerID := ids.GenerateTestID()

	// common.AllGetsServer
	require.NoError(t, engine.GetStateSummaryFrontier(ctx, nodeID, 0))
	require.NoError(t, engine.GetAcceptedStateSummary(ctx, nodeID, 0, set.Set[uint64]{}))
	require.NoError(t, engine.GetAcceptedFrontier(ctx, nodeID, 0))
	require.NoError(t, engine.GetAccepted(ctx, nodeID, 0, set.Set[ids.ID]{}))
	require.NoError(t, engine.GetAncestors(ctx, nodeID, 0, containerID))
	require.NoError(t, engine.Get(ctx, nodeID, 0, containerID))

	// common.StateSummaryFrontierHandler
	require.NoError(t, engine.StateSummaryFrontier(ctx, nodeID, 0, nil))
	require.NoError(t, engine.GetStateSummaryFrontierFailed(ctx, nodeID, 0))

	// common.AcceptedStateSummaryHandler
	require.NoError(t, engine.AcceptedStateSummary(ctx, nodeID, 0, set.Set[ids.ID]{}))
	require.NoError(t, engine.GetAcceptedStateSummaryFailed(ctx, nodeID, 0))

	// common.AcceptedFrontierHandler
	require.NoError(t, engine.AcceptedFrontier(ctx, nodeID, 0, containerID))
	require.NoError(t, engine.GetAcceptedFrontierFailed(ctx, nodeID, 0))

	// common.AcceptedHandler
	require.NoError(t, engine.Accepted(ctx, nodeID, 0, set.Set[ids.ID]{}))
	require.NoError(t, engine.GetAcceptedFailed(ctx, nodeID, 0))

	// common.AncestorsHandler
	require.NoError(t, engine.Ancestors(ctx, nodeID, 0, nil))
	require.NoError(t, engine.GetAncestorsFailed(ctx, nodeID, 0))

	// common.PutHandler
	require.NoError(t, engine.Put(ctx, nodeID, 0, nil))
	require.NoError(t, engine.GetFailed(ctx, nodeID, 0))

	// common.QueryHandler
	require.NoError(t, engine.PullQuery(ctx, nodeID, 0, containerID, 0))
	require.NoError(t, engine.PushQuery(ctx, nodeID, 0, nil, 0))

	// common.ChitsHandler
	require.NoError(t, engine.Chits(ctx, nodeID, 0, containerID, containerID, 0))
	require.NoError(t, engine.QueryFailed(ctx, nodeID, 0))

	// common.AppHandler
	require.NoError(t, engine.AppRequest(ctx, nodeID, 0, time.Time{}, nil))
	require.NoError(t, engine.AppResponse(ctx, nodeID, 0, nil))
	require.NoError(t, engine.AppRequestFailed(ctx, nodeID, 0, &common.AppError{}))
	require.NoError(t, engine.AppGossip(ctx, nodeID, nil))

	// common.InternalHandler
	require.NoError(t, engine.Connected(ctx, nodeID, &version.Application{}))
	require.NoError(t, engine.Disconnected(ctx, nodeID))
	require.NoError(t, engine.Gossip(ctx))
	require.NoError(t, engine.Notify(ctx, common.PendingTxs))

	// common.SimplexHandler
	require.NoError(t, engine.Simplex(ctx, nodeID, &wire.Simplex{}))
}

func TestGetTickInterval(t *testing.T) {
	maxNetworkDelay := 2 * time.Second
	params := &simplexparams.Parameters{
		MaxNetworkDelay:    5 * time.Second,
		MaxRebroadcastWait: 2 * time.Second,
	}
	tick := getTickInterval(params)
	require.Equal(t, maxNetworkDelay/10, tick)
}

func TestSimplexEngineRejectsMalformedSimplexMessages(t *testing.T) {
	t.Skip("TODO: re-add once the engine is wired in with the instance")
	configs := newNetworkConfigs(t, 4)
	ctx := t.Context()

	config := configs[0]

	engine, err := NewEngine(ctx, config)
	require.NoError(t, err)

	config.VM.(*wrappedVM).ParseBlockF = func(_ context.Context, _ []byte) (snowman.Block, error) { //nolint:unparam
		return newTestBlock(newBlockConfig{}).Block, nil
	}

	require.NoError(t, engine.Start(ctx, 1))

	blockHeader := wire.BlockHeader{
		ProtocolMetadata: p2pProtocolMetadata,
		Digest:           digest,
	}
	signature := wire.Signature{Signer: signer, Value: []byte("signature")}
	qcBytes := buildQCBytes(t, configs)

	tests := []struct {
		name        string
		msg         *wire.Simplex
		expectedErr error
	}{
		{
			name:        "Simplex_missing_message",
			msg:         &wire.Simplex{},
			expectedErr: errUnknownMessageType,
		},
		// --- BlockProposal ---
		{
			name: "BlockProposal missing block",
			msg: &wire.Simplex{
				BlockProposal: &wire.BlockProposal{},
			},
			expectedErr: errNilField,
		},
		{
			name: "BlockProposal_missing_vote",
			msg: &wire.Simplex{
				BlockProposal: &wire.BlockProposal{
					Block: blockBytes,
					Vote:  wire.Vote{},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "BlockProposal_missing_vote_block_header",
			msg: &wire.Simplex{
				BlockProposal: &wire.BlockProposal{
					Block: blockBytes,
					Vote: wire.Vote{
						BlockHeader: wire.BlockHeader{},
						Signature:   signature,
					},
				},
			},
			expectedErr: nil,
		},
		{
			name: "BlockProposal_missing_vote_signature",
			msg: &wire.Simplex{
				BlockProposal: &wire.BlockProposal{
					Block: blockBytes,
					Vote: wire.Vote{
						BlockHeader: blockHeader,
						Signature:   wire.Signature{},
					},
				},
			},
			expectedErr: errInvalidSigner,
		},
		// --- Vote ---
		{
			name: "Vote_missing_block_header",
			msg: &wire.Simplex{
				Vote: &wire.Vote{
					BlockHeader: wire.BlockHeader{},
					Signature:   signature,
				},
			},
			expectedErr: nil,
		},
		{
			name: "Vote_missing_signature",
			msg: &wire.Simplex{
				Vote: &wire.Vote{
					BlockHeader: blockHeader,
					Signature:   wire.Signature{},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "Vote_missing_signature_signer",
			msg: &wire.Simplex{
				Vote: &wire.Vote{
					BlockHeader: blockHeader,
					Signature:   wire.Signature{Signer: nil, Value: signature.Value},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "Vote_missing_signature_value",
			msg: &wire.Simplex{
				Vote: &wire.Vote{
					BlockHeader: blockHeader,
					Signature:   wire.Signature{Signer: signer, Value: nil},
				},
			},
			expectedErr: nil,
		},
		{
			name: "Vote_with_invalid_signer",
			msg: &wire.Simplex{
				Vote: &wire.Vote{
					BlockHeader: wire.BlockHeader{
						ProtocolMetadata: p2pProtocolMetadata,
						Digest:           digest,
					},
					Signature: wire.Signature{
						Signer: []byte{1, 2, 3}, Value: []byte{4},
					},
				},
			},
			expectedErr: errInvalidSigner,
		},
		// --- EmptyVote ---
		{
			name: "EmptyVote_missing_metadata",
			msg: &wire.Simplex{
				EmptyVote: &wire.EmptyVote{
					Metadata:  wire.EmptyVoteMetadata{},
					Signature: signature,
				},
			},
			expectedErr: nil,
		},
		{
			name: "EmptyVote_missing_signature",
			msg: &wire.Simplex{
				EmptyVote: &wire.EmptyVote{
					Metadata:  wire.EmptyVoteMetadata{Epoch: 1, Round: 1},
					Signature: wire.Signature{},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "EmptyVote_missing_signature_signer",
			msg: &wire.Simplex{
				EmptyVote: &wire.EmptyVote{
					Metadata:  wire.EmptyVoteMetadata{Epoch: 1, Round: 1},
					Signature: wire.Signature{Signer: nil, Value: signature.Value},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "EmptyVote_missing_signature_value",
			msg: &wire.Simplex{
				EmptyVote: &wire.EmptyVote{
					Metadata:  wire.EmptyVoteMetadata{Epoch: 1, Round: 1},
					Signature: wire.Signature{Signer: signer, Value: nil},
				},
			},
			expectedErr: nil,
		},
		// --- FinalizeVote ---
		{
			name: "FinalizeVote_missing_block_header",
			msg: &wire.Simplex{
				FinalizeVote: &wire.Vote{
					BlockHeader: wire.BlockHeader{},
					Signature:   signature,
				},
			},
			expectedErr: nil,
		},
		{
			name: "FinalizeVote_missing_signature",
			msg: &wire.Simplex{
				FinalizeVote: &wire.Vote{
					BlockHeader: blockHeader,
					Signature:   wire.Signature{},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "FinalizeVote_missing_signature_signer",
			msg: &wire.Simplex{
				FinalizeVote: &wire.Vote{
					BlockHeader: blockHeader,
					Signature:   wire.Signature{Signer: nil, Value: signature.Value},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "FinalizeVote_missing_signature_value",
			msg: &wire.Simplex{
				FinalizeVote: &wire.Vote{
					BlockHeader: blockHeader,
					Signature:   wire.Signature{Signer: signer, Value: nil},
				},
			},
			expectedErr: nil,
		},
		// --- Notarization ---
		{
			name: "Notarization_missing_block_header",
			msg: &wire.Simplex{
				Notarization: &wire.QuorumCertificate{
					BlockHeader:       wire.BlockHeader{},
					QuorumCertificate: qcBytes,
				},
			},
			expectedErr: nil,
		},
		{
			name: "Notarization with nil QC",
			msg: &wire.Simplex{
				Notarization: &wire.QuorumCertificate{
					BlockHeader: wire.BlockHeader{
						ProtocolMetadata: p2pProtocolMetadata,
						Digest:           digest,
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- EmptyNotarization ---
		{
			name: "EmptyNotarization_missing_metadata",
			msg: &wire.Simplex{
				EmptyNotarization: &wire.EmptyNotarization{
					Metadata:          wire.EmptyVoteMetadata{},
					QuorumCertificate: qcBytes,
				},
			},
			expectedErr: nil,
		},
		{
			name: "EmptyNotarization with nil QC",
			msg: &wire.Simplex{
				EmptyNotarization: &wire.EmptyNotarization{
					Metadata: wire.EmptyVoteMetadata{
						Epoch: 1, Round: 1,
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- Finalization ---
		{
			name: "Finalization_missing_block_header",
			msg: &wire.Simplex{
				Finalization: &wire.QuorumCertificate{
					BlockHeader:       wire.BlockHeader{},
					QuorumCertificate: qcBytes,
				},
			},
			expectedErr: nil,
		},
		{
			name: "Finalization with nil QC",
			msg: &wire.Simplex{
				Finalization: &wire.QuorumCertificate{
					BlockHeader: wire.BlockHeader{
						ProtocolMetadata: p2pProtocolMetadata,
						Digest:           digest,
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- ReplicationRequest ---
		{
			name: "ReplicationRequest missing seqs/round (allowed)",
			msg: &wire.Simplex{
				ReplicationRequest: &wire.ReplicationRequest{},
			},
			expectedErr: nil,
		},
		// --- ReplicationResponse ---
		{
			name: "ReplicationResponse with nil latest_round and nil latest_seq (allowed)",
			msg: &wire.Simplex{
				ReplicationResponse: &wire.ReplicationResponse{},
			},
			expectedErr: nil,
		},
		// --- ReplicationResponse fields ---
		{
			name: "ReplicationResponse_empty_data_entry",
			msg: &wire.Simplex{
				ReplicationResponse: &wire.ReplicationResponse{
					Data: []wire.QuorumRound{{}},
				},
			},
			expectedErr: nil,
		},
		{
			name: "ReplicationResponse with malformed latest_round",
			msg: &wire.Simplex{
				ReplicationResponse: &wire.ReplicationResponse{
					LatestRound: &wire.QuorumRound{
						Notarization: &wire.QuorumCertificate{},
					},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "ReplicationResponse with malformed latest_seq",
			msg: &wire.Simplex{
				ReplicationResponse: &wire.ReplicationResponse{
					LatestSeq: &wire.QuorumRound{
						Finalization: &wire.QuorumCertificate{},
					},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "ReplicationResponse_empty_latest_round",
			msg: &wire.Simplex{
				ReplicationResponse: &wire.ReplicationResponse{
					LatestRound: &wire.QuorumRound{},
				},
			},
			expectedErr: nil,
		},
		{
			name: "ReplicationResponse_empty_latest_seq",
			msg: &wire.Simplex{
				ReplicationResponse: &wire.ReplicationResponse{
					LatestSeq: &wire.QuorumRound{},
				},
			},
			expectedErr: nil,
		},
		// --- BlockDigestRequest ---
		{
			name: "BlockDigestRequest_missing_digest",
			msg: &wire.Simplex{
				BlockDigestRequest: &wire.BlockDigestRequest{
					Seq:    1,
					Digest: wire.Digest{},
				},
			},
			expectedErr: nil,
		},
		{
			name: "BlockDigestRequest_missing_seq",
			msg: &wire.Simplex{
				BlockDigestRequest: &wire.BlockDigestRequest{
					Seq:    0,
					Digest: digest,
				},
			},
			expectedErr: nil,
		},
		// --- AuxiliaryInfo ---
		{
			name: "AuxiliaryInfo with no data (allowed)",
			msg: &wire.Simplex{
				AuxiliaryInfo: &wire.AuxiliaryInfo{},
			},
			expectedErr: nil,
		},
		// --- EpochTransitionApproval ---
		{
			name: "EpochTransitionApproval with missing node ID",
			msg: &wire.Simplex{
				EpochTransitionApproval: &wire.ValidatorSetApproval{
					AuxInfoDigest: digest[:],
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "EpochTransitionApproval with invalid node ID",
			msg: &wire.Simplex{
				EpochTransitionApproval: &wire.ValidatorSetApproval{
					NodeID:        []byte{1, 2, 3},
					AuxInfoDigest: digest[:],
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "EpochTransitionApproval_missing_aux_info_digest",
			msg: &wire.Simplex{
				EpochTransitionApproval: &wire.ValidatorSetApproval{
					NodeID:        signer,
					AuxInfoDigest: nil,
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		{
			name: "EpochTransitionApproval with invalid aux info digest",
			msg: &wire.Simplex{
				EpochTransitionApproval: &wire.ValidatorSetApproval{
					NodeID:        signer,
					AuxInfoDigest: []byte{1, 2, 3},
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		{
			name: "EpochTransitionApproval with no signature (allowed)",
			msg: &wire.Simplex{
				EpochTransitionApproval: &wire.ValidatorSetApproval{
					NodeID:        signer,
					AuxInfoDigest: digest[:],
				},
			},
			expectedErr: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := engine.p2pToSimplexMessage(ctx, tt.msg)
			require.ErrorIs(t, err, tt.expectedErr)
		})
	}
}

// -----------------------------------------------------------------------------
// Shared Test Data
// -----------------------------------------------------------------------------

var (
	// The block's seq must be above the last non-Simplex height (the genesis height in tests),
	// otherwise it is decoded as a legacy block and re-encoded without its Simplex metadata.
	parsedBlock = simplex.ParsedBlock{
		StateMachineBlock: metadata.StateMachineBlock{
			InnerBlock: newBlock(snowmantest.Genesis, newBlockTracker(newTestVM())),
			Metadata: metadata.StateMachineMetadata{
				SimplexProtocolMetadata: simplexcommon.ProtocolMetadata{Seq: 1},
			},
		},
	}
	blockBytes = parsedBlock.Bytes()
	digest     = wire.Digest(parsedBlock.Digest())

	nodeID = ids.GenerateTestNodeID()
	signer = nodeID[:]
)

// -----------------------------------------------------------------------------
// Predefined Messages (no QC dependency)
// -----------------------------------------------------------------------------

var (
	p2pProtocolMetadata = wire.ProtocolMetadata{
		Version: 1,
		Epoch:   42,
		Round:   7,
		Seq:     100,
		Prev:    digest,
	}
	// BlockProposal
	simplexBlockProposal = &wire.Simplex{
		ChainID: []byte("chain-1"),
		BlockProposal: &wire.BlockProposal{
			Block: blockBytes,
			Vote: wire.Vote{
				BlockHeader: wire.BlockHeader{
					ProtocolMetadata: p2pProtocolMetadata,
					Digest:           digest,
				},
				Signature: wire.Signature{Signer: signer, Value: []byte("signature")},
			},
		},
	}

	// Vote
	simplexVote = &wire.Simplex{
		ChainID: []byte("chain-1"),
		Vote: &wire.Vote{
			BlockHeader: wire.BlockHeader{
				ProtocolMetadata: wire.ProtocolMetadata{
					Version: 1, Epoch: 1, Round: 1, Seq: 1, Prev: digest,
				},
				Digest: digest,
			},
			Signature: wire.Signature{Signer: signer, Value: []byte("vote-sig")},
		},
	}

	// EmptyVote
	simplexEmptyVote = &wire.Simplex{
		ChainID: []byte("chain-1"),
		EmptyVote: &wire.EmptyVote{
			Metadata:  wire.EmptyVoteMetadata{Epoch: 1, Round: 1},
			Signature: wire.Signature{Signer: signer, Value: []byte("emptyvote-sig")},
		},
	}

	// FinalizeVote
	simplexFinalizeVote = &wire.Simplex{
		ChainID: []byte("chain-1"),
		FinalizeVote: &wire.Vote{
			BlockHeader: wire.BlockHeader{
				ProtocolMetadata: wire.ProtocolMetadata{
					Version: 1, Epoch: 2, Round: 5, Seq: 50, Prev: digest,
				},
				Digest: digest,
			},
			Signature: wire.Signature{Signer: signer, Value: []byte("finalize-sig")},
		},
	}

	// ReplicationRequest
	simplexReplicationRequest = &wire.Simplex{
		ChainID: []byte("chain-1"),
		ReplicationRequest: &wire.ReplicationRequest{
			Seqs:               []uint64{1, 2, 3},
			LatestRound:        42,
			Rounds:             []uint64{4, 5},
			LatestFinalizedSeq: 3,
		},
	}

	// BlockDigestRequest
	simplexBlockDigestRequest = &wire.Simplex{
		ChainID: []byte("chain-1"),
		BlockDigestRequest: &wire.BlockDigestRequest{
			Seq:    1,
			Digest: digest,
		},
	}

	// AuxiliaryInfo
	simplexAuxiliaryInfo = &wire.Simplex{
		ChainID: []byte("chain-1"),
		AuxiliaryInfo: &wire.AuxiliaryInfo{
			Epoch:   1,
			Version: 1,
			Data:    []byte("aux-info"),
		},
	}

	// EpochTransitionApproval
	simplexEpochTransitionApproval = &wire.Simplex{
		ChainID: []byte("chain-1"),
		EpochTransitionApproval: &wire.ValidatorSetApproval{
			NodeID:        signer,
			AuxInfoDigest: digest[:],
			PChainHeight:  1,
			Signature:     []byte("approval-sig"),
		},
	}
)

// -----------------------------------------------------------------------------
// QC Builder
// -----------------------------------------------------------------------------

func buildQCWithBytes(t testing.TB, configs []*Config, msg []byte) []byte {
	t.Helper()

	sigs := make([]simplexcommon.Signature, 0, len(configs))

	for _, config := range configs {
		signer, _, err := NewBLSAuth(config)
		require.NoError(t, err)
		sig, err := signer.Sign(msg)
		require.NoError(t, err)
		sigs = append(sigs, simplexcommon.Signature{
			Signer: simplexcommon.NodeIDFromAvalancheID(config.Ctx.NodeID),
			Value:  sig,
		})
	}

	_, verifier, err := NewBLSAuth(configs[0])
	require.NoError(t, err)
	agg := SignatureAggregator{verifier: &verifier}

	qc, err := agg.Aggregate(sigs)
	require.NoError(t, err)
	return qc.Bytes()
}

func buildQCBytes(t testing.TB, configs []*Config) []byte {
	return buildQCWithBytes(t, configs, []byte("test message"))
}

// -----------------------------------------------------------------------------
// QC-Dependent Message Constructors
// -----------------------------------------------------------------------------

func NewNotarizationMessage(qcBytes []byte) *wire.Simplex {
	return &wire.Simplex{
		ChainID: []byte("chain-1"),
		Notarization: &wire.QuorumCertificate{
			BlockHeader: wire.BlockHeader{
				ProtocolMetadata: wire.ProtocolMetadata{
					Version: 1, Epoch: 3, Round: 8, Seq: 75, Prev: digest,
				},
				Digest: digest,
			},
			QuorumCertificate: qcBytes,
		},
	}
}

func NewEmptyNotarizationMessage(qcBytes []byte) *wire.Simplex {
	return &wire.Simplex{
		ChainID: []byte("chain-1"),
		EmptyNotarization: &wire.EmptyNotarization{
			Metadata:          wire.EmptyVoteMetadata{Epoch: 1, Round: 1},
			QuorumCertificate: qcBytes,
		},
	}
}

func NewFinalizationMessage(qcBytes []byte) *wire.Simplex {
	return &wire.Simplex{
		ChainID: []byte("chain-1"),
		Finalization: &wire.QuorumCertificate{
			BlockHeader: wire.BlockHeader{
				ProtocolMetadata: wire.ProtocolMetadata{
					Version: 1, Epoch: 5, Round: 11, Seq: 120, Prev: digest,
				},
				Digest: digest,
			},
			QuorumCertificate: qcBytes,
		},
	}
}

func NewReplicationResponseMessage(qcBytes []byte) *wire.Simplex {
	return &wire.Simplex{
		ChainID: []byte("chain-1"),
		ReplicationResponse: &wire.ReplicationResponse{
			Data: []wire.QuorumRound{
				{
					Block: blockBytes,
					Notarization: &wire.QuorumCertificate{
						BlockHeader: wire.BlockHeader{
							ProtocolMetadata: wire.ProtocolMetadata{
								Version: 1, Epoch: 6, Round: 13, Seq: 150, Prev: digest,
							},
							Digest: digest,
						},
						QuorumCertificate: qcBytes,
					},
				},
			},
			LatestRound: &wire.QuorumRound{Block: blockBytes},
			LatestSeq:   &wire.QuorumRound{Block: blockBytes},
		},
	}
}

func FuzzSimplexVotes(f *testing.F) {
	f.Fuzz(func(t *testing.T, digestBytes []byte, signer []byte, epoch, round, seq uint64, version uint8) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		var blockDigest wire.Digest
		copy(blockDigest[:], digestBytes)
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			Vote: &wire.Vote{
				BlockHeader: wire.BlockHeader{
					ProtocolMetadata: wire.ProtocolMetadata{
						Version: version,
						Epoch:   epoch,
						Round:   round,
						Seq:     seq,
						Prev:    blockDigest,
					},
					Digest: blockDigest,
				},
				Signature: wire.Signature{Signer: signer, Value: []byte("vote-sig")},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexEmptyVotes(f *testing.F) {
	f.Fuzz(func(t *testing.T, signer []byte, epoch, round uint64, signerValue []byte) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			EmptyVote: &wire.EmptyVote{
				Metadata:  wire.EmptyVoteMetadata{Epoch: epoch, Round: round},
				Signature: wire.Signature{Signer: signer, Value: signerValue},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexFinalizeVotes(f *testing.F) {
	f.Fuzz(func(t *testing.T, signer []byte, signerValue []byte, digestBytes []byte, epoch, round, seq uint64, version uint8) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		var blockDigest wire.Digest
		copy(blockDigest[:], digestBytes)
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			FinalizeVote: &wire.Vote{
				BlockHeader: wire.BlockHeader{
					ProtocolMetadata: wire.ProtocolMetadata{
						Version: version,
						Epoch:   epoch,
						Round:   round,
						Seq:     seq,
						Prev:    blockDigest,
					},
					Digest: blockDigest,
				},
				Signature: wire.Signature{Signer: signer, Value: signerValue},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexNotarizations(f *testing.F) {
	qc := buildQCWithBytes(f, newConfigsForQC(f), []byte("fuzz qc message"))

	f.Fuzz(func(t *testing.T, digestBytes []byte, epoch, round, seq uint64, version uint8) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		var blockDigest wire.Digest
		copy(blockDigest[:], digestBytes)
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			Notarization: &wire.QuorumCertificate{
				BlockHeader: wire.BlockHeader{
					ProtocolMetadata: wire.ProtocolMetadata{
						Version: version,
						Epoch:   epoch,
						Round:   round,
						Seq:     seq,
						Prev:    blockDigest,
					},
					Digest: blockDigest,
				},
				QuorumCertificate: qc,
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexFinalizations(f *testing.F) {
	qc := buildQCWithBytes(f, newConfigsForQC(f), []byte("fuzz qc message"))

	f.Fuzz(func(t *testing.T, digestBytes []byte, epoch, round, seq uint64, version uint8) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		var blockDigest wire.Digest
		copy(blockDigest[:], digestBytes)
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			Finalization: &wire.QuorumCertificate{
				BlockHeader: wire.BlockHeader{
					ProtocolMetadata: wire.ProtocolMetadata{
						Version: version,
						Epoch:   epoch,
						Round:   round,
						Seq:     seq,
						Prev:    blockDigest,
					},
					Digest: blockDigest,
				},
				QuorumCertificate: qc,
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexReplicationRequests(f *testing.F) {
	f.Fuzz(func(t *testing.T, seq1, seq2, seq3, latestRound, round1, round2, latestFinalizedSeq uint64) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			ReplicationRequest: &wire.ReplicationRequest{
				Seqs:               []uint64{seq1, seq2, seq3},
				LatestRound:        latestRound,
				Rounds:             []uint64{round1, round2},
				LatestFinalizedSeq: latestFinalizedSeq,
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexReplicationResponses(f *testing.F) {
	qc := buildQCWithBytes(f, newConfigsForQC(f), []byte("fuzz qc message"))

	f.Fuzz(func(t *testing.T, digestBytes []byte, epoch, round, seq uint64, version uint8) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		var blockDigest wire.Digest
		copy(blockDigest[:], digestBytes)
		engine, configs := setupEngineForFuzz(t)

		blockHeader := wire.BlockHeader{
			ProtocolMetadata: wire.ProtocolMetadata{
				Version: version,
				Epoch:   epoch,
				Round:   round,
				Seq:     seq,
				Prev:    blockDigest,
			},
			Digest: blockDigest,
		}
		msg := &wire.Simplex{
			ReplicationResponse: &wire.ReplicationResponse{
				Data: []wire.QuorumRound{
					{
						Block: blockBytes,
						Notarization: &wire.QuorumCertificate{
							BlockHeader:       blockHeader,
							QuorumCertificate: qc,
						},
					},
				},
				LatestRound: &wire.QuorumRound{Block: blockBytes},
				LatestSeq: &wire.QuorumRound{
					Block: blockBytes,
					Finalization: &wire.QuorumCertificate{
						BlockHeader:       blockHeader,
						QuorumCertificate: qc,
					},
				},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexBlockProposals(f *testing.F) {
	f.Fuzz(func(t *testing.T, blockBytes []byte, digestBytes []byte, round, epoch, seq uint64, version uint8) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		var blockDigest wire.Digest
		copy(blockDigest[:], digestBytes)
		engine, configs := setupEngineForFuzz(t)
		msg := &wire.Simplex{
			ChainID: []byte("chain-1"),
			BlockProposal: &wire.BlockProposal{
				Block: blockBytes,
				Vote: wire.Vote{
					BlockHeader: wire.BlockHeader{
						ProtocolMetadata: wire.ProtocolMetadata{
							Version: version,
							Epoch:   epoch,
							Round:   round,
							Seq:     seq,
							Prev:    blockDigest,
						},
						Digest: blockDigest,
					},
					Signature: wire.Signature{Signer: signer, Value: []byte("signature")},
				},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexEmptyNotarizations(f *testing.F) {
	qc := buildQCWithBytes(f, newConfigsForQC(f), []byte("fuzz qc message"))

	f.Fuzz(func(t *testing.T, round uint64, epoch uint64) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)
		msg := &wire.Simplex{
			EmptyNotarization: &wire.EmptyNotarization{
				Metadata:          wire.EmptyVoteMetadata{Epoch: epoch, Round: round},
				QuorumCertificate: qc,
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexBlockDigestRequests(f *testing.F) {
	f.Fuzz(func(t *testing.T, seq uint64, digestBytes []byte) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		var digest wire.Digest
		copy(digest[:], digestBytes)
		msg := &wire.Simplex{
			BlockDigestRequest: &wire.BlockDigestRequest{
				Seq:    seq,
				Digest: digest,
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexAuxiliaryInfos(f *testing.F) {
	f.Fuzz(func(t *testing.T, epoch uint64, version uint32, data []byte) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			AuxiliaryInfo: &wire.AuxiliaryInfo{
				Epoch:   epoch,
				Version: version,
				Data:    data,
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexEpochTransitionApprovals(f *testing.F) {
	f.Fuzz(func(t *testing.T, nodeID, auxInfoDigest []byte, pChainHeight uint64, signature []byte) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &wire.Simplex{
			EpochTransitionApproval: &wire.ValidatorSetApproval{
				NodeID:        nodeID,
				AuxInfoDigest: auxInfoDigest,
				PChainHeight:  pChainHeight,
				Signature:     signature,
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func setupEngineForFuzz(t *testing.T) (*Engine, []*Config) {
	configs := createSimplexEngineConfig(t, reuseKeys)

	signer := BLSSigner{
		chainID:   configs[0].Ctx.ChainID,
		networkID: constants.UnitTestID,
		signBLS:   cachedBLSKey.Sign,
	}

	verifier := createVerifierForFuzz(configs[0])

	ctx := t.Context()
	engine, err := newEngineWithSignerVerifier(ctx, configs[0], signer, verifier)
	require.NoError(t, err)

	t.Cleanup(func() {
		require.NoError(t, engine.Shutdown(ctx))
	})

	// We start the epoch directly instead of calling engine.Start because we want to avoid starting the engine's internal ticker.
	// We don't need the ticker because it won't have enough time to tick during the fuzz iteration.
	require.NoError(t, engine.epoch.Start())

	return engine, configs
}

func setupEngine(t *testing.T) (*Engine, []*Config) {
	configs := createSimplexEngineConfig(t, noKeyReuse)

	engine, err := NewEngine(t.Context(), configs[0])
	require.NoError(t, err)

	t.Cleanup(func() {
		require.NoError(t, engine.Shutdown(t.Context()))
	})

	require.NoError(t, engine.Start(t.Context(), 1))
	md := engine.epoch.Metadata()
	require.Equal(t, uint64(1), md.Seq)
	require.Equal(t, uint64(1), md.Round)
	return engine, configs
}

func createSimplexEngineConfig(t *testing.T, reuseKeys keyReuseOption) []*Config {
	configs := newNetworkConfigsWithKeyReuse(t, 4, reuseKeys)

	config := configs[0]

	config.VM.(*wrappedVM).ParseBlockF = func(_ context.Context, _ []byte) (snowman.Block, error) {
		return newTestBlock(newBlockConfig{}).Block, nil
	}
	return configs
}

func createVerifierForFuzz(config *Config) BLSVerifier {
	verifier := BLSVerifier{
		nodeID2PK: make(map[ids.NodeID]*bls.PublicKey),
		networkID: config.Ctx.NetworkID,
		chainID:   config.Ctx.ChainID,
	}

	nodeIDs := make([]ids.NodeID, 0, len(config.Params.InitialValidators))
	for _, node := range config.Params.InitialValidators {
		verifier.nodeID2PK[node.NodeID] = cachedBLSKey.PublicKey()
		nodeIDs = append(nodeIDs, node.NodeID)
	}
	utils.Sort(nodeIDs)
	verifier.canonicalNodeIDs = nodeIDs
	verifier.canonicalNodeIDIndices = make(map[ids.NodeID]int, len(nodeIDs))
	for i, nodeID := range nodeIDs {
		verifier.canonicalNodeIDIndices[nodeID] = i
	}

	return verifier
}
