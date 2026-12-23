// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package simplex

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/proto/pb/p2p"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman"
	"github.com/ava-labs/avalanchego/snow/consensus/snowman/snowmantest"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/utils"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"
	"github.com/ava-labs/avalanchego/utils/set"
	"github.com/ava-labs/avalanchego/version"

	"github.com/ava-labs/avalanchego/graft/simplex"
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
	for _, msg := range allSimplexMessages(buildQCBytes(t, configs)) {
		t.Run(fmt.Sprintf("%T", msg.GetMessage()), func(t *testing.T) {
			decoded, err := engine.p2pToSimplexMessage(t.Context(), msg)
			require.NoError(t, err)

			// We receive blocks, but we send verified blocks.
			encoded, err := simplexMessageToP2P(chainID, toVerifiedMessage(t, decoded))
			require.NoError(t, err)

			// The chain ID isn't part of the simplex message, so encode uses its own.
			expected := proto.Clone(msg).(*p2p.Simplex)
			expected.ChainId = chainID[:]
			require.True(t, proto.Equal(expected, encoded), "expected %v, got %v", expected, encoded)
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

// allSimplexMessages returns a message of every simplex message type.
func allSimplexMessages(qcBytes []byte) []*p2p.Simplex {
	return []*p2p.Simplex{
		simplexBlockProposal,
		simplexVote,
		simplexEmptyVote,
		simplexFinalizeVote,
		NewNotarizationMessage(qcBytes),
		NewEmptyNotarizationMessage(qcBytes),
		NewFinalizationMessage(qcBytes),
		simplexReplicationRequest,
		NewReplicationResponseMessage(qcBytes),
		simplexBlockDigestRequest,
		simplexAuxiliaryInfo,
		simplexEpochTransitionApproval,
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
	require.NoError(t, engine.Simplex(ctx, nodeID, &p2p.Simplex{}))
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

	tests := []struct {
		name        string
		msg         *p2p.Simplex
		expectedErr error
	}{
		// --- BlockProposal ---
		{
			name: "BlockProposal missing block",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_BlockProposal{
					BlockProposal: &p2p.BlockProposal{},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "BlockProposal missing vote",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_BlockProposal{
					BlockProposal: &p2p.BlockProposal{
						Block: blockBytes,
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- Vote ---
		{
			name: "Vote with nil header",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_Vote{
					Vote: &p2p.Vote{},
				},
			},
			expectedErr: errNilField,
		},
		// --- EmptyVote ---
		{
			name: "EmptyVote with nil metadata",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EmptyVote{
					EmptyVote: &p2p.EmptyVote{},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "EmptyVote with nil signature",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EmptyVote{
					EmptyVote: &p2p.EmptyVote{
						Metadata: &p2p.EmptyVoteMetadata{
							Epoch: 1, Round: 1,
						},
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- FinalizeVote ---
		{
			name: "FinalizeVote missing header + sig",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_FinalizeVote{
					FinalizeVote: &p2p.Vote{},
				},
			},
			expectedErr: errNilField,
		},
		// --- Notarization ---
		{
			name: "Notarization with nil BlockHeader",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_Notarization{
					Notarization: &p2p.QuorumCertificate{},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "Notarization with nil QC",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_Notarization{
					Notarization: &p2p.QuorumCertificate{
						BlockHeader: &p2p.BlockHeader{
							Metadata: p2pProtocolMetadata,
							Digest:   digest[:],
						},
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- EmptyNotarization ---
		{
			name: "EmptyNotarization with nil metadata",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EmptyNotarization{
					EmptyNotarization: &p2p.EmptyNotarization{},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "EmptyNotarization with nil QC",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EmptyNotarization{
					EmptyNotarization: &p2p.EmptyNotarization{
						Metadata: &p2p.EmptyVoteMetadata{
							Epoch: 1, Round: 1,
						},
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- Finalization ---
		{
			name: "Finalization with nil BlockHeader",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_Finalization{
					Finalization: &p2p.QuorumCertificate{},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "Finalization with nil QC",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_Finalization{
					Finalization: &p2p.QuorumCertificate{
						BlockHeader: &p2p.BlockHeader{
							Metadata: p2pProtocolMetadata,
							Digest:   digest[:],
						},
					},
				},
			},
			expectedErr: errNilField,
		},
		// --- ReplicationRequest ---
		{
			name: "ReplicationRequest missing seqs/round (allowed)",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_ReplicationRequest{
					ReplicationRequest: &p2p.ReplicationRequest{},
				},
			},
			expectedErr: nil,
		},
		// --- ReplicationResponse ---
		{
			name: "ReplicationResponse with nil latest_round and nil latest_seq (allowed)",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_ReplicationResponse{
					ReplicationResponse: &p2p.ReplicationResponse{},
				},
			},
			expectedErr: nil,
		},
		// --- Edge case: invalid digest ---
		{
			name: "Vote with invalid digest length",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_Vote{
					Vote: &p2p.Vote{
						BlockHeader: &p2p.BlockHeader{
							Metadata: &p2p.ProtocolMetadata{},
						},
						Signature: &p2p.Signature{
							Signer: []byte{1, 2, 3}, Value: []byte{4},
						},
					},
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		{
			name: "Vote with invalid signer",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_Vote{
					Vote: &p2p.Vote{
						BlockHeader: &p2p.BlockHeader{
							Metadata: p2pProtocolMetadata,
							Digest:   digest[:],
						},
						Signature: &p2p.Signature{
							Signer: []byte{1, 2, 3}, Value: []byte{4},
						},
					},
				},
			},
			expectedErr: errInvalidSigner,
		},
		// --- ReplicationResponse fields ---
		{
			name: "ReplicationResponse with nil data entry",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_ReplicationResponse{
					ReplicationResponse: &p2p.ReplicationResponse{
						Data: []*p2p.QuorumRound{nil},
					},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "ReplicationResponse with malformed latest_round",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_ReplicationResponse{
					ReplicationResponse: &p2p.ReplicationResponse{
						LatestRound: &p2p.QuorumRound{
							Notarization: &p2p.QuorumCertificate{},
						},
					},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "ReplicationResponse with malformed latest_seq",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_ReplicationResponse{
					ReplicationResponse: &p2p.ReplicationResponse{
						LatestSeq: &p2p.QuorumRound{
							Finalization: &p2p.QuorumCertificate{},
						},
					},
				},
			},
			expectedErr: errNilField,
		},
		{
			name: "ReplicationResponse with latest_seq invalid digest",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_ReplicationResponse{
					ReplicationResponse: &p2p.ReplicationResponse{
						LatestSeq: &p2p.QuorumRound{
							Finalization: &p2p.QuorumCertificate{
								BlockHeader: &p2p.BlockHeader{
									Metadata: p2pProtocolMetadata,
									Digest:   []byte{1, 2, 3},
								},
							},
						},
					},
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		// --- BlockDigestRequest ---
		{
			name: "BlockDigestRequest with missing digest",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_BlockDigestRequest{
					BlockDigestRequest: &p2p.BlockDigestRequest{Seq: 1},
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		{
			name: "BlockDigestRequest with invalid digest length(too short)",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_BlockDigestRequest{
					BlockDigestRequest: &p2p.BlockDigestRequest{
						Seq:    1,
						Digest: digest[:31],
					},
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		{
			name: "BlockDigestRequest with invalid digest length(too long)",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_BlockDigestRequest{
					BlockDigestRequest: &p2p.BlockDigestRequest{
						Seq:    1,
						Digest: append(digest[:], byte(1), byte(2)),
					},
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		// --- AuxiliaryInfo ---
		{
			name: "AuxiliaryInfo with no data (allowed)",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_AuxiliaryInfo{
					AuxiliaryInfo: &p2p.AuxiliaryInfo{},
				},
			},
			expectedErr: nil,
		},
		// --- EpochTransitionApproval ---
		{
			name: "EpochTransitionApproval with missing node ID",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EpochTransitionApproval{
					EpochTransitionApproval: &p2p.ValidatorSetApproval{
						AuxInfoDigest: digest[:],
					},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "EpochTransitionApproval with invalid node ID",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EpochTransitionApproval{
					EpochTransitionApproval: &p2p.ValidatorSetApproval{
						NodeId:        []byte{1, 2, 3},
						AuxInfoDigest: digest[:],
					},
				},
			},
			expectedErr: errInvalidSigner,
		},
		{
			name: "EpochTransitionApproval with invalid aux info digest",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EpochTransitionApproval{
					EpochTransitionApproval: &p2p.ValidatorSetApproval{
						NodeId:        signer,
						AuxInfoDigest: []byte{1, 2, 3},
					},
				},
			},
			expectedErr: errInvalidDigestLength,
		},
		{
			name: "EpochTransitionApproval with no signature (allowed)",
			msg: &p2p.Simplex{
				Message: &p2p.Simplex_EpochTransitionApproval{
					EpochTransitionApproval: &p2p.ValidatorSetApproval{
						NodeId:        signer,
						AuxInfoDigest: digest[:],
					},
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
	blockBytes    = parsedBlock.Bytes()
	digest        = parsedBlock.Digest()
	blockMetadata = &simplexcommon.ProtocolMetadata{
		Version: 1,
		Epoch:   2,
		Round:   3,
		Seq:     4,
		Prev:    simplexcommon.Digest{0x1, 0x2, 0x3, 0x4},
	}

	nodeID = ids.GenerateTestNodeID()
	signer = nodeID[:]
)

// -----------------------------------------------------------------------------
// Predefined Messages (no QC dependency)
// -----------------------------------------------------------------------------

var (
	p2pProtocolMetadata = &p2p.ProtocolMetadata{
		Version: 1,
		Epoch:   42,
		Round:   7,
		Seq:     100,
		Prev:    digest[:],
	}
	// BlockProposal
	simplexBlockProposal = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_BlockProposal{
			BlockProposal: &p2p.BlockProposal{
				Block: blockBytes,
				Vote: &p2p.Vote{
					BlockHeader: &p2p.BlockHeader{
						Metadata: p2pProtocolMetadata,
						Digest:   digest[:],
					},
					Signature: &p2p.Signature{Signer: signer, Value: []byte("signature")},
				},
			},
		},
	}

	// Vote
	simplexVote = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_Vote{
			Vote: &p2p.Vote{
				BlockHeader: &p2p.BlockHeader{
					Metadata: &p2p.ProtocolMetadata{
						Version: 1, Epoch: 1, Round: 1, Seq: 1, Prev: digest[:],
					},
					Digest: digest[:],
				},
				Signature: &p2p.Signature{Signer: signer, Value: []byte("vote-sig")},
			},
		},
	}

	// EmptyVote
	simplexEmptyVote = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_EmptyVote{
			EmptyVote: &p2p.EmptyVote{
				Metadata:  &p2p.EmptyVoteMetadata{Epoch: 1, Round: 1},
				Signature: &p2p.Signature{Signer: signer, Value: []byte("emptyvote-sig")},
			},
		},
	}

	// FinalizeVote
	simplexFinalizeVote = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_FinalizeVote{
			FinalizeVote: &p2p.Vote{
				BlockHeader: &p2p.BlockHeader{
					Metadata: &p2p.ProtocolMetadata{
						Version: 1, Epoch: 2, Round: 5, Seq: 50, Prev: digest[:],
					},
					Digest: digest[:],
				},
				Signature: &p2p.Signature{Signer: signer, Value: []byte("finalize-sig")},
			},
		},
	}

	// ReplicationRequest
	simplexReplicationRequest = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_ReplicationRequest{
			ReplicationRequest: &p2p.ReplicationRequest{
				Seqs:               []uint64{1, 2, 3},
				LatestRound:        42,
				Rounds:             []uint64{4, 5},
				LatestFinalizedSeq: 3,
			},
		},
	}

	// BlockDigestRequest
	simplexBlockDigestRequest = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_BlockDigestRequest{
			BlockDigestRequest: &p2p.BlockDigestRequest{
				Seq:    1,
				Digest: digest[:],
			},
		},
	}

	// AuxiliaryInfo
	simplexAuxiliaryInfo = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_AuxiliaryInfo{
			AuxiliaryInfo: &p2p.AuxiliaryInfo{
				Epoch:   1,
				Version: 1,
				Data:    []byte("aux-info"),
			},
		},
	}

	// EpochTransitionApproval
	simplexEpochTransitionApproval = &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_EpochTransitionApproval{
			EpochTransitionApproval: &p2p.ValidatorSetApproval{
				NodeId:        signer,
				AuxInfoDigest: digest[:],
				PChainHeight:  1,
				Signature:     []byte("approval-sig"),
			},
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

func NewNotarizationMessage(qcBytes []byte) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_Notarization{
			Notarization: &p2p.QuorumCertificate{
				BlockHeader: &p2p.BlockHeader{
					Metadata: &p2p.ProtocolMetadata{
						Version: 1, Epoch: 3, Round: 8, Seq: 75, Prev: digest[:],
					},
					Digest: digest[:],
				},
				QuorumCertificate: qcBytes,
			},
		},
	}
}

func NewEmptyNotarizationMessage(qcBytes []byte) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_EmptyNotarization{
			EmptyNotarization: &p2p.EmptyNotarization{
				Metadata:          &p2p.EmptyVoteMetadata{Epoch: 1, Round: 1},
				QuorumCertificate: qcBytes,
			},
		},
	}
}

func NewFinalizationMessage(qcBytes []byte) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_Finalization{
			Finalization: &p2p.QuorumCertificate{
				BlockHeader: &p2p.BlockHeader{
					Metadata: &p2p.ProtocolMetadata{
						Version: 1, Epoch: 5, Round: 11, Seq: 120, Prev: digest[:],
					},
					Digest: digest[:],
				},
				QuorumCertificate: qcBytes,
			},
		},
	}
}

func NewReplicationResponseMessage(qcBytes []byte) *p2p.Simplex {
	return &p2p.Simplex{
		ChainId: []byte("chain-1"),
		Message: &p2p.Simplex_ReplicationResponse{
			ReplicationResponse: &p2p.ReplicationResponse{
				Data: []*p2p.QuorumRound{
					{
						Block: blockBytes,
						Notarization: &p2p.QuorumCertificate{
							BlockHeader: &p2p.BlockHeader{
								Metadata: &p2p.ProtocolMetadata{
									Version: 1, Epoch: 6, Round: 13, Seq: 150, Prev: digest[:],
								},
								Digest: digest[:],
							},
							QuorumCertificate: qcBytes,
						},
					},
				},
				LatestRound: &p2p.QuorumRound{Block: blockBytes},
				LatestSeq:   &p2p.QuorumRound{Block: blockBytes},
			},
		},
	}
}

func FuzzSimplexVotes(f *testing.F) {
	f.Fuzz(func(t *testing.T, blockDigest []byte, signer []byte, epoch, round, seq uint64, version uint32) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_Vote{
				Vote: &p2p.Vote{
					BlockHeader: &p2p.BlockHeader{
						Metadata: &p2p.ProtocolMetadata{
							Version: version,
							Epoch:   epoch,
							Round:   round,
							Seq:     seq,
							Prev:    blockDigest,
						},
						Digest: blockDigest,
					},
					Signature: &p2p.Signature{Signer: signer, Value: []byte("vote-sig")},
				},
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

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_EmptyVote{
				EmptyVote: &p2p.EmptyVote{
					Metadata:  &p2p.EmptyVoteMetadata{Epoch: epoch, Round: round},
					Signature: &p2p.Signature{Signer: signer, Value: signerValue},
				},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexFinalizeVotes(f *testing.F) {
	f.Fuzz(func(t *testing.T, signer []byte, signerValue []byte, blockDigest []byte, epoch, round, seq uint64, version uint32) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_FinalizeVote{
				FinalizeVote: &p2p.Vote{
					BlockHeader: &p2p.BlockHeader{
						Metadata: &p2p.ProtocolMetadata{
							Version: version,
							Epoch:   epoch,
							Round:   round,
							Seq:     seq,
							Prev:    blockDigest,
						},
						Digest: blockDigest,
					},
					Signature: &p2p.Signature{Signer: signer, Value: signerValue},
				},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexNotarizations(f *testing.F) {
	qc := buildQCWithBytes(f, newConfigsForQC(f), []byte("fuzz qc message"))

	f.Fuzz(func(t *testing.T, blockDigest []byte, epoch, round, seq uint64, version uint32) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_Notarization{
				Notarization: &p2p.QuorumCertificate{
					BlockHeader: &p2p.BlockHeader{
						Metadata: &p2p.ProtocolMetadata{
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
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexFinalizations(f *testing.F) {
	qc := buildQCWithBytes(f, newConfigsForQC(f), []byte("fuzz qc message"))

	f.Fuzz(func(t *testing.T, blockDigest []byte, epoch, round, seq uint64, version uint32) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_Finalization{
				Finalization: &p2p.QuorumCertificate{
					BlockHeader: &p2p.BlockHeader{
						Metadata: &p2p.ProtocolMetadata{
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

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_ReplicationRequest{
				ReplicationRequest: &p2p.ReplicationRequest{
					Seqs:               []uint64{seq1, seq2, seq3},
					LatestRound:        latestRound,
					Rounds:             []uint64{round1, round2},
					LatestFinalizedSeq: latestFinalizedSeq,
				},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexReplicationResponses(f *testing.F) {
	qc := buildQCWithBytes(f, newConfigsForQC(f), []byte("fuzz qc message"))

	f.Fuzz(func(t *testing.T, blockDigest []byte, epoch, round, seq uint64, version uint32) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		blockHeader := &p2p.BlockHeader{
			Metadata: &p2p.ProtocolMetadata{
				Version: version,
				Epoch:   epoch,
				Round:   round,
				Seq:     seq,
				Prev:    blockDigest,
			},
			Digest: blockDigest,
		}
		msg := &p2p.Simplex{
			Message: &p2p.Simplex_ReplicationResponse{
				ReplicationResponse: &p2p.ReplicationResponse{
					Data: []*p2p.QuorumRound{
						{
							Block: blockBytes,
							Notarization: &p2p.QuorumCertificate{
								BlockHeader:       blockHeader,
								QuorumCertificate: qc,
							},
						},
					},
					LatestRound: &p2p.QuorumRound{Block: blockBytes},
					LatestSeq: &p2p.QuorumRound{
						Block: blockBytes,
						Finalization: &p2p.QuorumCertificate{
							BlockHeader:       blockHeader,
							QuorumCertificate: qc,
						},
					},
				},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexBlockProposals(f *testing.F) {
	f.Fuzz(func(t *testing.T, blockBytes []byte, blockDigest []byte, round, epoch, seq uint64, version uint32) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)
		msg := &p2p.Simplex{
			ChainId: []byte("chain-1"),
			Message: &p2p.Simplex_BlockProposal{
				BlockProposal: &p2p.BlockProposal{
					Block: blockBytes,
					Vote: &p2p.Vote{
						BlockHeader: &p2p.BlockHeader{
							Metadata: &p2p.ProtocolMetadata{
								Version: version,
								Epoch:   epoch,
								Round:   round,
								Seq:     seq,
								Prev:    blockDigest,
							},
							Digest: blockDigest,
						},
						Signature: &p2p.Signature{Signer: signer, Value: []byte("signature")},
					},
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
		msg := &p2p.Simplex{
			Message: &p2p.Simplex_EmptyNotarization{
				EmptyNotarization: &p2p.EmptyNotarization{
					Metadata:          &p2p.EmptyVoteMetadata{Epoch: epoch, Round: round},
					QuorumCertificate: qc,
				},
			},
		}

		require.NoError(t, engine.Simplex(ctx, configs[1].Ctx.NodeID, msg))
	})
}

func FuzzSimplexBlockDigestRequests(f *testing.F) {
	f.Fuzz(func(t *testing.T, seq uint64, blockDigest []byte) {
		t.Skip("TODO: re-add once the engine is wired in with the instance")
		ctx := t.Context()
		engine, configs := setupEngineForFuzz(t)

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_BlockDigestRequest{
				BlockDigestRequest: &p2p.BlockDigestRequest{
					Seq:    seq,
					Digest: blockDigest,
				},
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

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_AuxiliaryInfo{
				AuxiliaryInfo: &p2p.AuxiliaryInfo{
					Epoch:   epoch,
					Version: version,
					Data:    data,
				},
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

		msg := &p2p.Simplex{
			Message: &p2p.Simplex_EpochTransitionApproval{
				EpochTransitionApproval: &p2p.ValidatorSetApproval{
					NodeId:        nodeID,
					AuxInfoDigest: auxInfoDigest,
					PChainHeight:  pChainHeight,
					Signature:     signature,
				},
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
