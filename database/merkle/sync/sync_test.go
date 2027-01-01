// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package sync

import (
	"bytes"
	"context"
	"errors"
	"math"
	"math/rand"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ava-labs/libevm/libevm/options"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"google.golang.org/protobuf/proto"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/network/p2p"
	"github.com/ava-labs/avalanchego/network/p2p/peertracker"
	"github.com/ava-labs/avalanchego/network/p2p/peertracker/peertrackertest"
	"github.com/ava-labs/avalanchego/snow/engine/common"
	"github.com/ava-labs/avalanchego/utils/logging"
	"github.com/ava-labs/avalanchego/utils/maybe"
	"github.com/ava-labs/avalanchego/version"

	pb "github.com/ava-labs/avalanchego/proto/pb/sync"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

type marshaler struct{}

type proofDouble struct {
	newRoot ids.ID
}

var _ Marshaler[*proofDouble] = marshaler{}

func (marshaler) Marshal(p *proofDouble) ([]byte, error) {
	return p.newRoot[:], nil
}

func (marshaler) Unmarshal(b []byte) (*proofDouble, error) {
	newRoot, err := ids.ToID(b)
	if err != nil {
		return nil, err
	}
	return &proofDouble{newRoot: newRoot}, nil
}

type db struct {
	id ids.ID
}

var _ DB[*proofDouble, *proofDouble] = (*db)(nil)

func (db *db) GetMerkleRoot(context.Context) (ids.ID, error) {
	return db.id, nil
}

func (*db) Clear() error {
	return nil
}

func (db *db) CommitChangeProof(ctx context.Context, end maybe.Maybe[[]byte], proof *proofDouble) (maybe.Maybe[[]byte], error) {
	if proof.newRoot == ids.Empty {
		return midPoint(end, maybe.Nothing[[]byte]()), nil
	}

	db.id = proof.newRoot
	return maybe.Nothing[[]byte](), nil
}

func (db *db) CommitRangeProof(ctx context.Context, start maybe.Maybe[[]byte], end maybe.Maybe[[]byte], proof *proofDouble) (maybe.Maybe[[]byte], error) {
	if proof.newRoot == ids.Empty {
		return midPoint(start, end), nil
	}

	db.id = proof.newRoot
	return maybe.Nothing[[]byte](), nil
}

//nolint:revive // unused parameter clarifies method signature
func (*db) GetChangeProof(ctx context.Context, startRootID ids.ID, endRootID ids.ID, start maybe.Maybe[[]byte], end maybe.Maybe[[]byte], maxLength int) (*proofDouble, error) {
	return &proofDouble{}, nil
}

//nolint:revive // unused parameter clarifies method signature
func (*db) GetRangeProofAtRoot(ctx context.Context, rootID ids.ID, start maybe.Maybe[[]byte], end maybe.Maybe[[]byte], maxLength int) (*proofDouble, error) {
	return &proofDouble{}, nil
}

//nolint:revive // unused parameter clarifies method signature
func (*db) VerifyChangeProof(ctx context.Context, proof *proofDouble, start maybe.Maybe[[]byte], end maybe.Maybe[[]byte], expectedEndRootID ids.ID, maxLength int) error {
	return nil
}

//nolint:revive // unused parameter clarifies method signature
func (*db) VerifyRangeProof(ctx context.Context, proof *proofDouble, start maybe.Maybe[[]byte], end maybe.Maybe[[]byte], expectedEndRootID ids.ID, maxLength int) error {
	return nil
}

func marshalRangeProofResponse(t *testing.T, p *proofDouble) []byte {
	t.Helper()

	inner, err := marshaler{}.Marshal(p)
	require.NoError(t, err)
	b, err := proto.Marshal(&pb.ProofResponse{
		Response: &pb.ProofResponse_RangeProof{RangeProof: inner},
	})
	require.NoError(t, err)
	return b
}

func marshalChangeProofResponse(t *testing.T, p *proofDouble) []byte {
	t.Helper()

	inner, err := marshaler{}.Marshal(p)
	require.NoError(t, err)
	b, err := proto.Marshal(&pb.ProofResponse{
		Response: &pb.ProofResponse_ChangeProof{ChangeProof: inner},
	})
	require.NoError(t, err)
	return b
}

func marshalNilProofResponse(t *testing.T, _ *proofDouble) []byte {
	t.Helper()
	b, err := proto.Marshal(&pb.ProofResponse{})
	require.NoError(t, err)
	return b
}

type (
	// sut is the syncer under test, always over the proof doubles.
	sut = Syncer[*proofDouble, *proofDouble]

	sutConfig struct {
		db DB[*proofDouble, *proofDouble]
	}
	sutOption = options.Option[sutConfig]
)

// withDB syncs into d rather than an empty database.
func withDB(d DB[*proofDouble, *proofDouble]) sutOption {
	return options.Func[sutConfig](func(c *sutConfig) {
		c.db = d
	})
}

// selfClient returns a client that routes back to handler.
func selfClient(t *testing.T, ctx context.Context, handler p2p.Handler) *peertracker.Client {
	t.Helper()

	return peertrackertest.NewSelfClient(t, ctx, ids.EmptyNodeID, handler)
}

// newSUT returns a syncer targeting targetRoot that fetches through client.
func newSUT(
	t *testing.T,
	targetRoot ids.ID,
	client *peertracker.Client,
	opts ...sutOption,
) *sut {
	t.Helper()

	cfg := options.ApplyTo(&sutConfig{db: &db{id: ids.Empty}}, opts...)

	syncer, err := NewSyncer(
		cfg.db,
		Config[*proofDouble, *proofDouble]{
			TargetRoot:           targetRoot,
			RangeProofMarshaler:  marshaler{},
			ChangeProofMarshaler: marshaler{},
			ProofClient:          client,
			// Several cases end the sync by cancellation, which the syncer
			// logs at Error.
			Log:                   logging.NoLog{},
			SimultaneousWorkLimit: 1,
		},
		prometheus.NewRegistry(),
	)
	require.NoError(t, err)
	return syncer
}

func Test_Sync_RangeProofRequest(t *testing.T) {
	tests := []struct {
		name               string
		createTestResponse func(t *testing.T, p *proofDouble) []byte
		expectRetried      bool
	}{
		{
			name:               "range_proof_response",
			createTestResponse: marshalRangeProofResponse,
		},
		{
			name:               "change_proof_response",
			createTestResponse: marshalChangeProofResponse,
			expectRetried:      true,
		},
		{
			name:               "nil_response",
			createTestResponse: marshalNilProofResponse,
			expectRetried:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			targetRoot := ids.GenerateTestID()
			clientDB := &db{id: ids.Empty}

			var (
				alreadySent bool
				retried     bool
			)
			testResponse := tt.createTestResponse(t, &proofDouble{newRoot: targetRoot})
			finishingResponse := marshalRangeProofResponse(t, &proofDouble{newRoot: targetRoot})
			handler := p2p.TestHandler{
				AppRequestF: func(_ context.Context, _ ids.NodeID, _ time.Time, _ []byte) ([]byte, *common.AppError) {
					if alreadySent {
						// the first request must have failed.
						retried = true
						return finishingResponse, nil
					}
					alreadySent = true
					return testResponse, nil
				},
			}

			syncer := newSUT(t, targetRoot, selfClient(t, ctx, handler), withDB(clientDB))
			require.NoErrorf(t, syncer.Sync(ctx), "%T.Sync()", syncer)
			require.Equal(t, tt.expectRetried, retried, "retry behavior mismatch")
		})
	}
}

func Test_Sync_ChangeProofRequest(t *testing.T) {
	tests := []struct {
		name               string
		createTestResponse func(t *testing.T, p *proofDouble) []byte
		expectRetried      bool
	}{
		{
			name:               "change_proof_response",
			createTestResponse: marshalChangeProofResponse,
		},
		{
			name:               "range_proof_response",
			createTestResponse: marshalRangeProofResponse,
		},
		{
			name:               "nil_response",
			createTestResponse: marshalNilProofResponse,
			expectRetried:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			clientDB := &db{id: ids.Empty}
			originalTarget := ids.GenerateTestID()
			newTarget := ids.GenerateTestID()

			var syncer *Syncer[*proofDouble, *proofDouble]
			callCount := 0
			retried := false
			setupResponse := marshalRangeProofResponse(t, &proofDouble{newRoot: originalTarget}) // enqueues change proof work
			testResponse := tt.createTestResponse(t, &proofDouble{newRoot: newTarget})           // actual test
			finishingResponse := marshalChangeProofResponse(t, &proofDouble{newRoot: newTarget}) // graceful finishing sync
			handler := p2p.TestHandler{
				AppRequestF: func(_ context.Context, _ ids.NodeID, _ time.Time, _ []byte) ([]byte, *common.AppError) {
					callCount++
					switch callCount {
					case 1:
						// The first request is always a range proof. Answer it
						// correctly then update the sync target so the completed work
						// is stale. The syncer re-enqueues the range with
						// originalTarget as localRootID, triggering two new work items.
						// Note: [Syncer.enqueueWork] splits the original work, so that's why it's two work items.
						assert.NoErrorf(t, syncer.UpdateSyncTarget(newTarget), "%T.UpdateSyncTarget()", syncer)
						return setupResponse, nil
					case 2, 3:
						// These requests would normally finish the sync, so we test the response handling here.
						return testResponse, nil
					default:
						// This indicates that the test interceptor didn't finish the sync.
						// Allow correct proofs to finish.
						retried = true
						return finishingResponse, nil
					}
				},
			}

			syncer = newSUT(t, originalTarget, selfClient(t, ctx, handler), withDB(clientDB))

			require.NoErrorf(t, syncer.Sync(ctx), "%T.Sync()", syncer)
			require.Equal(t, tt.expectRetried, retried, "unexpected retry of failed change proof request")
		})
	}
}

func Test_Sync_BusyContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	clientDB := &db{id: ids.Empty}

	// Ensure the single thread doing work is blocked.
	// This will cause the syncer to wait for more incoming work on the cond var,
	// testing a path where the response handler is never called.
	ch := make(chan struct{})
	defer close(ch) // avoid leaking the goroutine
	blockingHandler := p2p.TestHandler{
		AppRequestF: func(_ context.Context, _ ids.NodeID, _ time.Time, _ []byte) ([]byte, *common.AppError) {
			cancel()
			<-ch
			return nil, nil
		},
	}

	// The target must differ from clientDB's root and from [ids.Empty].
	syncer := newSUT(
		t,
		ids.GenerateTestID(),
		selfClient(t, ctx, blockingHandler),
		withDB(clientDB),
	)

	err := syncer.Sync(ctx)
	require.ErrorIs(t, err, context.Canceled)
}

// failingDB fails every range proof commit after the first, which leaves the
// rest of the range queued.
type failingDB struct {
	*db
	err       error
	committed bool
}

func (f *failingDB) CommitRangeProof(ctx context.Context, start maybe.Maybe[[]byte], end maybe.Maybe[[]byte], proof *proofDouble) (maybe.Maybe[[]byte], error) {
	if f.committed {
		return maybe.Nothing[[]byte](), f.err
	}
	f.committed = true
	return f.db.CommitRangeProof(ctx, start, end, proof)
}

// A fatal error MUST be returned, not the cancellation it triggers.
func TestSyncReturnsFirstFatalError(t *testing.T) {
	// Waits for the in-flight work that outlives [Syncer.Sync].
	synctest.Test(t, func(t *testing.T) {
		errCommit := errors.New("commit failed")
		response := marshalRangeProofResponse(t, &proofDouble{})
		handler := p2p.TestHandler{
			AppRequestF: func(context.Context, ids.NodeID, time.Time, []byte) ([]byte, *common.AppError) {
				return response, nil
			},
		}
		clientDB := &failingDB{
			db:  &db{},
			err: errCommit,
		}

		ctx := t.Context()
		syncer := newSUT(t, ids.GenerateTestID(), selfClient(t, ctx, handler), withDB(clientDB))
		require.ErrorIsf(t, syncer.Sync(ctx), errCommit, "%T.Sync()", syncer)
	})
}

func Test_Midpoint(t *testing.T) {
	require := require.New(t)

	mid := midPoint(maybe.Some([]byte{1, 255}), maybe.Some([]byte{2, 1}))
	require.Equal(maybe.Some([]byte{2, 0}), mid)

	mid = midPoint(maybe.Nothing[[]byte](), maybe.Some([]byte{255, 255, 0}))
	require.Equal(maybe.Some([]byte{127, 255, 128}), mid)

	mid = midPoint(maybe.Some([]byte{255, 255, 255}), maybe.Some([]byte{255, 255}))
	require.Equal(maybe.Some([]byte{255, 255, 127, 128}), mid)

	mid = midPoint(maybe.Nothing[[]byte](), maybe.Some([]byte{255}))
	require.Equal(maybe.Some([]byte{127, 127}), mid)

	mid = midPoint(maybe.Some([]byte{1, 255}), maybe.Some([]byte{255, 1}))
	require.Equal(maybe.Some([]byte{128, 128}), mid)

	mid = midPoint(maybe.Some([]byte{140, 255}), maybe.Some([]byte{141, 0}))
	require.Equal(maybe.Some([]byte{140, 255, 127}), mid)

	mid = midPoint(maybe.Some([]byte{126, 255}), maybe.Some([]byte{127}))
	require.Equal(maybe.Some([]byte{126, 255, 127}), mid)

	mid = midPoint(maybe.Nothing[[]byte](), maybe.Nothing[[]byte]())
	require.Equal(maybe.Some([]byte{127}), mid)

	low := midPoint(maybe.Nothing[[]byte](), mid)
	require.Equal(maybe.Some([]byte{63, 127}), low)

	high := midPoint(mid, maybe.Nothing[[]byte]())
	require.Equal(maybe.Some([]byte{191}), high)

	mid = midPoint(maybe.Some([]byte{255, 255}), maybe.Nothing[[]byte]())
	require.Equal(maybe.Some([]byte{255, 255, 127, 127}), mid)

	mid = midPoint(maybe.Some([]byte{255}), maybe.Nothing[[]byte]())
	require.Equal(maybe.Some([]byte{255, 127, 127}), mid)

	for i := 0; i < 5000; i++ {
		r := rand.New(rand.NewSource(int64(i)))

		start := make([]byte, r.Intn(99)+1)
		_, err := r.Read(start)
		require.NoError(err)

		end := make([]byte, r.Intn(99)+1)
		_, err = r.Read(end)
		require.NoError(err)

		for bytes.Equal(start, end) {
			_, err = r.Read(end)
			require.NoError(err)
		}

		if bytes.Compare(start, end) == 1 {
			start, end = end, start
		}

		mid = midPoint(maybe.Some(start), maybe.Some(end))
		require.Equal(-1, bytes.Compare(start, mid.Value()))
		require.Equal(-1, bytes.Compare(mid.Value(), end))
	}
}

// Shutting down must not de-score a peer that answered correctly.
func TestSyncerShutdownDoesNotDescorePeer(t *testing.T) {
	tests := []struct {
		name        string
		changeProof bool
	}{
		{
			name: "range_proof",
		},
		{
			name:        "change_proof",
			changeProof: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()

				targetRoot := ids.GenerateTestID()
				newTarget := ids.GenerateTestID()
				nodeID := ids.GenerateTestNodeID()

				rangeReply := marshalRangeProofResponse(t, &proofDouble{newRoot: targetRoot})
				parked := rangeReply
				if tt.changeProof {
					parked = marshalChangeProofResponse(t, &proofDouble{newRoot: newTarget})
				}

				// Parks mid-request so the syncer can be closed underneath it,
				// then serves a valid proof that arrives after the close.
				var syncer *Syncer[*proofDouble, *proofDouble]
				calls := 0
				served := make(chan struct{})
				release := make(chan struct{})
				handler := p2p.TestHandler{
					AppRequestF: func(_ context.Context, _ ids.NodeID, _ time.Time, _ []byte) ([]byte, *common.AppError) {
						calls++
						if tt.changeProof && calls == 1 {
							// Retarget so the completed range is stale and
							// the next request asks for changes.
							assert.NoErrorf(t, syncer.UpdateSyncTarget(newTarget), "%T.UpdateSyncTarget()", syncer)
							return rangeReply, nil
						}
						close(served)
						<-release
						return parked, nil
					},
				}

				tracker := peertrackertest.New(t)
				client := peertrackertest.NewSelfClientWithTracker(t, ctx, nodeID, handler, tracker)

				syncer = newSUT(t, targetRoot, client)

				syncErr := make(chan error, 1)
				go func() {
					syncErr <- syncer.Sync(ctx)
				}()

				// Close while the handler is parked, so its reply lands after the close.
				<-served
				closeMidSync(syncer)
				close(release)

				require.ErrorIsf(t, <-syncErr, context.Canceled, "%T.Sync()", syncer)
				// Sync returns when close cancels its context, so wait for the
				// in-flight reply to reach the scoring callback.
				synctest.Wait()

				assert.Truef(t, responsive(tracker, nodeID),
					"%T.ResponsivePeers() after shutdown, the peer served a valid proof", tracker)
			})
		})
	}
}

func TestSyncerScoresProofSource(t *testing.T) {
	tests := []struct {
		name       string
		validProof bool
		wantErr    error
	}{
		{
			name:       "valid_proof_keeps_the_peer_responsive",
			validProof: true,
		},
		{
			name: "unusable_proof_leaves_the_peer_unresponsive",
			// The handler ends the sync by cancelling on the second request.
			wantErr: context.Canceled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()

				targetRoot := ids.GenerateTestID()
				nodeID := ids.GenerateTestNodeID()
				response := marshalRangeProofResponse(t, &proofDouble{newRoot: targetRoot})

				// An unusable proof is retried forever, so stop the syncer from
				// inside the second request rather than racing it from outside.
				tracker := peertrackertest.New(t)
				served := 0
				handler := p2p.TestHandler{
					AppRequestF: func(_ context.Context, _ ids.NodeID, _ time.Time, _ []byte) ([]byte, *common.AppError) {
						served++
						if tt.validProof {
							return response, nil
						}
						if served > 1 {
							// A retry means the first proof was scored, and
							// cancelling below scores the second as a shutdown.
							synctest.Wait()
							assert.Falsef(t, responsive(tracker, nodeID),
								"%T.ResponsivePeers() after an unusable proof", tracker)
							cancel()
							return nil, &common.AppError{Code: 1, Message: "stop"}
						}
						return []byte{0xff, 0xff, 0xff}, nil
					},
				}

				syncer := newSUT(
					t,
					targetRoot,
					peertrackertest.NewSelfClientWithTracker(t, ctx, nodeID, handler, tracker),
				)

				require.ErrorIsf(t, syncer.Sync(ctx), tt.wantErr, "%T.Sync()", syncer)
				// Sync can return before the peer is scored, so wait for it.
				synctest.Wait()

				tracked := tracker.TrackedPeers()
				assert.Truef(t, tracked.Contains(nodeID), "%T.TrackedPeers()", tracker)
				assert.Equalf(t, tt.validProof, responsive(tracker, nodeID), "%T.ResponsivePeers()", tracker)
			})
		})
	}
}

// Losing every peer MUST NOT end the sync, because peers can reconnect.
func TestSyncerWaitsForPeers(t *testing.T) {
	tests := []struct {
		name        string
		changeProof bool
	}{
		{
			name: "range_proof",
		},
		{
			name:        "change_proof",
			changeProof: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const outage = time.Minute

				ctx := t.Context()
				nodeID := ids.GenerateTestNodeID()
				firstTarget := ids.GenerateTestID()
				firstReply := marshalRangeProofResponse(t, &proofDouble{newRoot: firstTarget})
				finalTarget := firstTarget
				finalReply := firstReply
				if tt.changeProof {
					finalTarget = ids.GenerateTestID()
					finalReply = marshalChangeProofResponse(t, &proofDouble{newRoot: finalTarget})
				}

				var (
					syncer  *Syncer[*proofDouble, *proofDouble]
					tracker = peertrackertest.New(t)
					start   = time.Now()
					served  = 0
				)
				handler := p2p.TestHandler{
					AppRequestF: func(context.Context, ids.NodeID, time.Time, []byte) ([]byte, *common.AppError) {
						served++
						if served > 1 {
							return finalReply, nil
						}

						tracker.Disconnected(nodeID)
						time.AfterFunc(outage, func() {
							tracker.Connected(nodeID, version.Current)
						})
						if tt.changeProof {
							// Retarget so the completed range is stale and the
							// next request asks for changes.
							assert.NoErrorf(t, syncer.UpdateSyncTarget(finalTarget), "%T.UpdateSyncTarget()", syncer)
							return firstReply, nil
						}
						return nil, common.ErrTimeout
					},
				}
				client := peertrackertest.NewSelfClientWithTracker(t, ctx, nodeID, handler, tracker)
				syncer = newSUT(t, firstTarget, client)

				require.NoErrorf(t, syncer.Sync(ctx), "%T.Sync()", syncer)
				require.GreaterOrEqual(t, time.Since(start), outage, "sync finished without a peer")
				// Sync can return before the last reply is scored.
				synctest.Wait()
			})
		})
	}
}

// Cancellation MUST end a sync that is waiting for peers.
func TestSyncerStopsWaitingForPeers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(time.Minute, cancel)

		tracker := peertrackertest.New(t)
		nodeID := ids.GenerateTestNodeID()
		client := peertrackertest.NewSelfClientWithTracker(t, ctx, nodeID, p2p.TestHandler{}, tracker)
		tracker.Disconnected(nodeID)

		syncer := newSUT(t, ids.GenerateTestID(), client)
		require.ErrorIsf(t, syncer.Sync(ctx), context.Canceled, "%T.Sync()", syncer)
		synctest.Wait()
	})
}

func responsive(tracker *peertracker.PeerTracker, nodeID ids.NodeID) bool {
	peers := tracker.ResponsivePeers()
	return peers.Contains(nodeID)
}

// closeMidSync orders the close before any in-flight reply.
func closeMidSync[R, C any](s *Syncer[R, C]) {
	s.workLock.Lock()
	defer s.workLock.Unlock()

	s.close()
}

func FuzzCalculateBackoffIsMonotonic(f *testing.F) {
	require.Equal(f, maxRetryWait, calculateBackoff(math.MaxInt), "calculateBackoff(math.MaxInt)")

	f.Add(0, 1)
	f.Add(-1, 0)
	f.Add(67, 68)
	f.Add(math.MinInt, math.MaxInt)
	f.Fuzz(func(t *testing.T, a, b int) {
		lo, hi := min(a, b), max(a, b)
		gotLo, gotHi := calculateBackoff(lo), calculateBackoff(hi)
		require.GreaterOrEqualf(t, gotLo, time.Duration(0), "calculateBackoff(%d)", lo)
		require.LessOrEqualf(t, gotLo, gotHi, "calculateBackoff(%d) <= calculateBackoff(%d)", lo, hi)
		require.LessOrEqualf(t, gotHi, maxRetryWait, "calculateBackoff(%d)", hi)
	})
}
