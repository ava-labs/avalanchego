// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package membership exercises certificate-based subnet membership end to end.
//
// A private subnet declares a membership CA. A node holding a certificate from that
// CA joins the subnet and follows its chain although it validates nothing and no
// other node has heard of it; a node presenting the stock self-signed
// certificate stays connected to the same validators and learns nothing about
// the subnet. Once a revocation list naming a holder's certificate is in the
// subnet config, that holder is treated like the stock node.
//
// The subnet's validators must start with a membership CA this spec mints, and the
// CA's signing key never leaves this process, so the spec starts a private
// network rather than using the suite's shared one.
package membership

import (
	"crypto/mldsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/api/info"
	"github.com/ava-labs/avalanchego/api/metrics"
	"github.com/ava-labs/avalanchego/chains"
	"github.com/ava-labs/avalanchego/config"
	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/message"
	"github.com/ava-labs/avalanchego/staking"
	"github.com/ava-labs/avalanchego/staking/stakingtest"
	"github.com/ava-labs/avalanchego/tests"
	"github.com/ava-labs/avalanchego/tests/fixture/e2e"
	"github.com/ava-labs/avalanchego/tests/fixture/subnet"
	"github.com/ava-labs/avalanchego/tests/fixture/tmpnet"
	"github.com/ava-labs/avalanchego/utils/crypto/secp256k1"
	"github.com/ava-labs/avalanchego/utils/units"
	"github.com/ava-labs/avalanchego/vms/example/xsvm/cmd/issue/transfer"

	xsvmapi "github.com/ava-labs/avalanchego/vms/example/xsvm/api"
)

const (
	subnetName          = "private-subnet"
	caCommonName        = "Test Membership CA"
	issuingCACommonName = "Test Nodes CA"

	// validatorCount is the fleet that is stood up once, before any
	// certificate is issued, and that is never touched again.
	validatorCount = 3

	// certValidity outlives the run, so that nothing here depends on the
	// expiry path.
	certValidity = time.Hour

	// joinTimeout bounds how long a member may take to bootstrap the subnet
	// chain after it starts.
	joinTimeout = 2 * time.Minute

	// exclusionWindow is how long a non-member is watched failing to
	// bootstrap. A member joins well inside it, so a non-member still stuck at
	// the end of it is stuck because it is not a member.
	exclusionWindow = 30 * time.Second

	// refusalWindow is how long a refused connection is watched staying
	// refused. The outsider has been dialing for the whole exclusion window by
	// the time this runs, so it only has to catch a connection that flaps.
	refusalWindow = 10 * time.Second

	pollInterval = time.Second
)

// Serial because the private network adds six nodes beside the shared one.
var _ = ginkgo.Describe("[Membership]", ginkgo.Label("membership"), ginkgo.Serial, func() {
	tc := e2e.NewTestContext()
	require := require.New(tc)

	ginkgo.It("admits certificate holders to a private subnet, excludes everyone else and evicts a revoked holder", func() {
		env := e2e.GetEnv(tc)
		sharedNetwork := env.GetNetwork()
		if sharedNetwork.DefaultRuntimeConfig.Kube != nil {
			ginkgo.Skip("bootstrapVia hands other nodes the staking address this process dials, which outside the cluster is a local port-forward")
		}

		tc.By("minting an ML-DSA membership CA and the ML-DSA intermediate that issues node certificates")
		membershipCA := stakingtest.NewRootCAWithKey(tc, caCommonName, certValidity, newMLDSAKey(tc))
		// The subnet trusts only the root, as a deployment does.
		issuingCA := membershipCA.NewIntermediateCAWithKey(tc, issuingCACommonName, certValidity, newMLDSAKey(tc))

		tc.By(fmt.Sprintf("starting %d validators of a private subnet that trusts the CA", validatorCount))
		network := tmpnet.NewDefaultNetwork("avalanchego-e2e-membership")
		network.Nodes = tmpnet.NewNodesOrPanic(validatorCount)
		// The suite's defaults carry settings like the upgrade config.
		network.DefaultFlags = tmpnet.FlagsMap{}
		network.DefaultFlags.SetDefaults(sharedNetwork.DefaultFlags)

		chainKey, err := secp256k1.NewPrivateKey()
		require.NoError(err)
		privateSubnet := subnet.NewXSVMOrPanic(subnetName, chainKey, network.Nodes...)
		// validatorOnly closes the subnet; the membership CA says who may be let
		// back in without validating it.
		privateSubnet.Config = tmpnet.ConfigMap{
			"validatorOnly":       true,
			"membershipCAContent": []string{string(membershipCA.CertPEM())},
		}
		network.Subnets = []*tmpnet.Subnet{privateSubnet}

		env.StartPrivateNetwork(network)
		// The shared network's metrics link would point at the wrong network.
		e2e.EmitMetricsLink = false

		var (
			validators = network.Nodes
			subnetID   = privateSubnet.SubnetID
			chain      = privateSubnet.Chains[0]
			chainID    = chain.ChainID
			observer   = validators[0]
		)
		tc.Log().Info("private subnet is running",
			zap.Stringer("subnetID", subnetID),
			zap.Stringer("chainID", chainID),
			zap.Stringers("validators", tmpnet.NodesToIDs(validators...)),
		)

		tc.By("accepting a transfer before any member exists")
		// Without it the chain would stay at genesis, which every node builds
		// itself, so joining would not move a single block.
		firstTransfer := issueTransfer(tc, observer, chain)
		awaitTransferAccepted(tc, chain, firstTransfer, validators...)

		tc.By("issuing an ML-DSA-signed certificate to a node that validates nothing")
		firstMember, firstLeaf := newMemberNode(tc, issuingCA, "member-1", subnetID)
		// Larger than a proposervm block may carry, so the handshake is what
		// has to accept it.
		require.Greater(len(firstLeaf.Raw), staking.MaxCertificateLen)
		e2e.AddEphemeralNode(tc, network, firstMember)
		awaitSubnetChain(tc, firstMember, chainID)

		tc.By("reading the transfer from the certificate holder")
		awaitTransferAccepted(tc, chain, firstTransfer, firstMember)

		tc.By("starting a node with a stock self-signed certificate")
		droppedBefore := droppedUnallowed(tc, validators)
		outsider := tmpnet.NewEphemeralNode(tmpnet.FlagsMap{
			config.TrackSubnetsKey: subnetID.String(),
		})
		outsider.Flags.SetDefaults(bootstrapVia(tc, network, firstMember))
		e2e.AddEphemeralNode(tc, network, outsider)
		tc.Log().Info("started a node with no certificate",
			zap.Stringer("nodeID", outsider.NodeID),
		)

		tc.By("confirming the outsider is connected to the subnet's validators")
		awaitPeered(tc, observer, outsider.NodeID)

		tc.By("confirming the validators drop the outsider's subnet messages")
		awaitDroppedUnallowed(tc, validators, droppedBefore)

		tc.By(fmt.Sprintf("confirming the outsider is still shut out after %s", exclusionWindow))
		requireNeverBootstraps(tc, outsider, chainID)
		// The validators never disconnected the outsider, they only never
		// answered it - a subnet's validators withhold data, they do not close
		// connections. Re-checking here is what makes that a claim rather than
		// an assumption.
		awaitPeered(tc, observer, outsider.NodeID)

		tc.By("onboarding a second member with an ML-DSA staking key by issuing it a certificate, and nothing else")
		// It signs its TLS handshake and its IP with ML-DSA, and it is the
		// member revoked below.
		certPEM, keyPEM := issuingCA.IssueNodeCertWithKey(tc, "member-2", certValidity, newMLDSAKey(tc))
		secondMember, secondLeaf := memberNode(tc, certPEM, keyPEM, "member-2", subnetID)
		secondMember.Flags.SetDefaults(bootstrapVia(tc, network, firstMember))
		e2e.AddEphemeralNode(tc, network, secondMember)
		awaitSubnetChain(tc, secondMember, chainID)

		tc.By("confirming connection admission honours the certificate too")
		// Both nodes were configured to dial member-1 and neither validates
		// anything, so the certificate is the only thing between them. Without
		// the dial there would be nothing to refuse: a non-validator's IP is
		// never gossiped, so no peer finds one by itself.
		awaitPeered(tc, firstMember, secondMember.NodeID)
		requireNotPeered(tc, firstMember, outsider.NodeID)

		tc.By("following the chain after bootstrap")
		// Neither member validates, so each learns of the new block only by
		// polling a validator and fetching it from one.
		secondTransfer := issueTransfer(tc, observer, chain)
		awaitTransferAccepted(tc, chain, secondTransfer, firstMember, secondMember)

		tc.By("confirming the outsider never heard from the subnet")
		requireNoPeerMessages(tc, outsider, chainID)

		tc.By("revoking the second member's certificate in the subnet config")
		crlPEM := issuingCA.CRLPEM(tc, 1, certValidity, secondLeaf)
		privateSubnet.Config["membershipCRLContent"] = []string{string(crlPEM)}

		tc.By("restarting the validators and the first member to load the list")
		// The subnet config is read at startup, as every other part of it is.
		restartNodes(tc, append(slices.Clone(validators), firstMember)...)

		tc.By("restarting the second member, which now has to bootstrap again")
		// It keeps its certificate. Having synced the chain before proves it
		// was a member; what it needs now is answers from validators that hold
		// the list. Its bootstrap flags still name the addresses the restarted
		// nodes listened on before, so they are taken afresh.
		for key, value := range bootstrapVia(tc, network, firstMember) {
			secondMember.Flags[key] = value
		}
		require.NoError(secondMember.Restart(tc.DefaultContext()))

		tc.By(fmt.Sprintf("confirming the revoked member is shut out like the outsider for %s", exclusionWindow))
		requireNeverBootstraps(tc, secondMember, chainID)

		tc.By("confirming connection admission refuses the revoked certificate")
		// The second member still dials the first, its bootstrapper, so this is
		// a refusal and not a dial that was never made.
		requireNotPeered(tc, firstMember, secondMember.NodeID)
	})
})

// restartNodes restarts [nodes] one at a time, so the subnet keeps a quorum,
// and waits for all of them to report healthy.
func restartNodes(tc tests.TestContext, nodes ...*tmpnet.Node) {
	ctx := tc.ContextWithTimeout(time.Duration(len(nodes)) * tests.DefaultTimeout)
	for _, node := range nodes {
		require.NoError(tc, node.Restart(ctx))
		require.NoError(tc, tmpnet.WaitForHealthyNodes(ctx, tc.Log(), []*tmpnet.Node{node}))
	}
}

// newMemberNode issues a staking certificate from [ca] and returns a node that
// presents it and tracks [subnetID], and the leaf a revocation would name.
func newMemberNode(
	tc tests.TestContext,
	ca *stakingtest.CA,
	commonName string,
	subnetID ids.ID,
) (*tmpnet.Node, *x509.Certificate) {
	certPEM, keyPEM := ca.IssueNodeCert(tc, commonName, certValidity)
	return memberNode(tc, certPEM, keyPEM, commonName, subnetID)
}

// memberNode returns a node that presents the staking certificate [certPEM],
// for [keyPEM], and tracks [subnetID], and the leaf a revocation would name.
//
// The leaf and its issuer travel with the node as its staking certificate, so
// the chain a validator verifies is the one the TLS handshake already carries.
func memberNode(
	tc tests.TestContext,
	certPEM, keyPEM []byte,
	commonName string,
	subnetID ids.ID,
) (*tmpnet.Node, *x509.Certificate) {
	block, _ := pem.Decode(certPEM)
	leaf, err := x509.ParseCertificate(block.Bytes)
	require.NoError(tc, err)

	memberNode := tmpnet.NewEphemeralNode(tmpnet.FlagsMap{
		config.StakingCertContentKey:   base64.StdEncoding.EncodeToString(certPEM),
		config.StakingTLSKeyContentKey: base64.StdEncoding.EncodeToString(keyPEM),
		config.TrackSubnetsKey:         subnetID.String(),
		// A private fleet's non-validator nodes run with this on, which is the
		// third thing membership decides: without a certificate, a node that
		// is not a validator itself drops every peer that is not a validator
		// or a beacon.
		config.NetworkRequireValidatorToConnectKey: "true",
	})
	// The node ID is a hash of the leaf, so it only exists once the
	// certificate does.
	require.NoError(tc, memberNode.EnsureNodeID())

	tc.Log().Info("issued a staking certificate",
		zap.String("commonName", commonName),
		zap.Stringer("nodeID", memberNode.NodeID),
	)
	return memberNode, leaf
}

// awaitSubnetChain blocks until [chainID] reports bootstrapped on [node].
func awaitSubnetChain(tc tests.TestContext, node *tmpnet.Node, chainID ids.ID) {
	var (
		client = info.NewClient(node.GetAccessibleURI())
		ctx    = tc.ContextWithTimeout(joinTimeout)
	)
	tc.Eventually(func() bool {
		bootstrapped, err := client.IsBootstrapped(ctx, chainID.String())
		return err == nil && bootstrapped
	}, joinTimeout, pollInterval, fmt.Sprintf("%s never bootstrapped the private subnet's chain", node.NodeID))
}

// issueTransfer issues a transfer from [chain]'s pre-funded key through [node]
// and returns the nonce it spends.
func issueTransfer(tc tests.TestContext, node *tmpnet.Node, chain *tmpnet.Chain) uint64 {
	status, err := transfer.Transfer(tc.DefaultContext(), &transfer.Config{
		URI:        node.GetAccessibleURI(),
		ChainID:    chain.ChainID,
		AssetID:    chain.ChainID,
		Amount:     units.Schmeckle,
		To:         e2e.NewPrivateKey(tc).Address(),
		PrivateKey: chain.PreFundedKey,
	})
	require.NoError(tc, err)
	return status.Nonce
}

// awaitTransferAccepted blocks until each of [nodes] has accepted the transfer
// that spent [nonce] of [chain]'s pre-funded key.
func awaitTransferAccepted(tc tests.TestContext, chain *tmpnet.Chain, nonce uint64, nodes ...*tmpnet.Node) {
	for _, node := range nodes {
		require.NoError(tc, xsvmapi.AwaitTxAccepted(
			tc.DefaultContext(),
			xsvmapi.NewClient(node.GetAccessibleURI(), chain.ChainID.String()),
			chain.PreFundedKey.Address(),
			nonce,
			pollInterval,
		))
	}
}

// requireNeverBootstraps waits for [node] to know about [chainID] - proving it
// tracks the subnet and started the chain - and then requires that the chain
// stays unbootstrapped for [exclusionWindow].
func requireNeverBootstraps(tc tests.TestContext, node *tmpnet.Node, chainID ids.ID) {
	var (
		client = info.NewClient(node.GetAccessibleURI())
		ctx    = tc.ContextWithTimeout(joinTimeout + exclusionWindow)
	)
	tc.Eventually(func() bool {
		_, err := client.IsBootstrapped(ctx, chainID.String())
		return err == nil
	}, joinTimeout, pollInterval, fmt.Sprintf("%s never started the private subnet's chain", node.NodeID))

	for deadline := time.Now().Add(exclusionWindow); time.Now().Before(deadline); time.Sleep(pollInterval) {
		bootstrapped, err := client.IsBootstrapped(ctx, chainID.String())
		require.NoError(tc, err)
		require.False(tc, bootstrapped, "%s bootstrapped a subnet it is not a member of", node.NodeID)
	}
}

// awaitPeered blocks until [observer] reports a connection to [nodeID].
func awaitPeered(tc tests.TestContext, observer *tmpnet.Node, nodeID ids.NodeID) {
	var (
		client = info.NewClient(observer.GetAccessibleURI())
		ctx    = tc.ContextWithTimeout(tests.DefaultTimeout)
	)
	tc.Eventually(func() bool {
		peers, err := client.Peers(ctx, []ids.NodeID{nodeID})
		return err == nil && len(peers) == 1
	}, tests.DefaultTimeout, pollInterval, fmt.Sprintf("%s never connected to %s", observer.NodeID, nodeID))
}

// bootstrapVia returns the bootstrap flags a node needs to dial [extra] on top
// of the network's own bootstrappers. A non-validator's IP is never gossiped,
// so without this nothing would ever try to connect to one, and a connection
// that was never attempted would prove nothing about admission.
func bootstrapVia(tc tests.TestContext, network *tmpnet.Network, extra *tmpnet.Node) tmpnet.FlagsMap {
	stakingAddress, cancel, err := extra.GetAccessibleStakingAddress(tc.ContextWithTimeout(tests.DefaultTimeout))
	require.NoError(tc, err)
	tc.DeferCleanup(cancel)

	ips, ids := network.GetBootstrapIPsAndIDs(nil)
	return tmpnet.FlagsMap{
		config.BootstrapIPsKey: strings.Join(append(ips, stakingAddress.String()), ","),
		config.BootstrapIDsKey: strings.Join(append(ids, extra.NodeID.String()), ","),
	}
}

// requireNotPeered requires that [observer] holds no connection to [nodeID]
// throughout [refusalWindow], having refused it at the handshake.
func requireNotPeered(tc tests.TestContext, observer *tmpnet.Node, nodeID ids.NodeID) {
	var (
		client = info.NewClient(observer.GetAccessibleURI())
		ctx    = tc.ContextWithTimeout(refusalWindow + tests.DefaultTimeout)
	)
	for deadline := time.Now().Add(refusalWindow); time.Now().Before(deadline); time.Sleep(pollInterval) {
		peers, err := client.Peers(ctx, []ids.NodeID{nodeID})
		require.NoError(tc, err)
		require.Empty(tc, peers, "%s accepted a connection from %s", observer.NodeID, nodeID)
	}
}

// requireNoPeerMessages requires that [node]'s handler for [chainID] asked
// peers for the chain and never handled an answer, or anything else a peer
// sent.
func requireNoPeerMessages(tc tests.TestContext, node *tmpnet.Node, chainID ids.ID) {
	handled := handledMessages(tc, node, chainID)
	// Its requests timed out, so an empty count below is not a node that
	// never asked.
	require.Positive(tc, handled[message.GetAcceptedFrontierFailedOp.String()], "%s never asked a peer for the chain", node.NodeID)
	// The handler also counts what the node tells itself: peers connecting,
	// its requests timing out, its own timers. Anything else came from a
	// peer.
	for op := range message.FailedToResponseOps {
		delete(handled, op.String())
	}
	for _, op := range []message.Op{message.ConnectedOp, message.DisconnectedOp, message.NotifyOp, message.GossipRequestOp} {
		delete(handled, op.String())
	}
	require.Empty(tc, handled, "%s handled messages from a peer", node.NodeID)
}

// handledMessages returns how many messages of each op [node]'s handler for
// [chainID] has processed.
func handledMessages(tc tests.TestContext, node *tmpnet.Node, chainID ids.ID) map[string]float64 {
	families, err := metrics.NewClient(node.GetAccessibleURI()).
		GetMetrics(tc.ContextWithTimeout(tests.DefaultTimeout))
	require.NoError(tc, err)

	handled := make(map[string]float64)
	for _, metric := range families["avalanche_handler_messages"].GetMetric() {
		labels := make(map[string]string)
		for _, label := range metric.GetLabel() {
			labels[label.GetName()] = label.GetValue()
		}
		if labels[chains.ChainLabel] == chainID.String() {
			handled[labels["op"]] = metric.GetCounter().GetValue()
		}
	}
	return handled
}

// droppedUnallowedMetric counts the enforcement point itself: the chain router
// refusing to hand a non-member's message to a subnet's handler.
const droppedUnallowedMetric = "avalanche_requests_dropped_unallowed"

// awaitDroppedUnallowed blocks until one of [validators] has dropped a message
// from a non-member since [before] was taken. The outsider is the only
// non-member connected, so the increase is its traffic.
func awaitDroppedUnallowed(tc tests.TestContext, validators []*tmpnet.Node, before map[ids.NodeID]float64) {
	tc.Eventually(func() bool {
		for nodeID, dropped := range droppedUnallowed(tc, validators) {
			if dropped > before[nodeID] {
				return true
			}
		}
		return false
	}, exclusionWindow, pollInterval, "no validator dropped a message from a non-member")
}

func droppedUnallowed(tc tests.TestContext, validators []*tmpnet.Node) map[ids.NodeID]float64 {
	dropped := make(map[ids.NodeID]float64, len(validators))
	for _, validator := range validators {
		families, err := metrics.NewClient(validator.GetAccessibleURI()).
			GetMetrics(tc.ContextWithTimeout(tests.DefaultTimeout))
		require.NoError(tc, err)

		for _, metric := range families[droppedUnallowedMetric].GetMetric() {
			dropped[validator.NodeID] = metric.GetCounter().GetValue()
		}
	}
	return dropped
}

func newMLDSAKey(tc tests.TestContext) *mldsa.PrivateKey {
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(tc, err)
	return key
}
