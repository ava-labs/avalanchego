// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package membership

import (
	"crypto/mldsa"

	"github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/staking"
	"github.com/ava-labs/avalanchego/staking/stakingtest"
	"github.com/ava-labs/avalanchego/tests"
	"github.com/ava-labs/avalanchego/tests/fixture/e2e"
)

// Serial for the same reason as [Membership]: the private network adds five
// nodes beside the shared one.
var _ = ginkgo.Describe("[Membership ML-DSA]", ginkgo.Label("membership"), ginkgo.Serial, func() {
	tc := e2e.NewTestContext()
	require := require.New(tc)

	ginkgo.It("admits nodes whose certificates a post-quantum CA signed, one with an ML-DSA staking key", func() {
		tc.By("minting an ML-DSA membership CA and an ML-DSA intermediate that issues node certificates")
		membershipCA := stakingtest.NewRootCAWithKey(tc, caCommonName, certValidity, newMLDSAKey(tc))
		issuingCA := membershipCA.NewIntermediateCAWithKey(tc, issuingCACommonName, certValidity, newMLDSAKey(tc))

		network, privateSubnet := startPrivateSubnet(tc, "avalanchego-e2e-membership-mldsa", membershipCA)
		var (
			subnetID = privateSubnet.SubnetID
			chainID  = privateSubnet.Chains[0].ChainID
		)

		tc.By("issuing an ML-DSA-signed certificate to a node that validates nothing")
		member, leaf := newMemberNode(tc, issuingCA, "member-1", subnetID)
		// Larger than a proposervm block may carry, so the handshake is what
		// has to accept it.
		require.Greater(len(leaf.Raw), staking.MaxCertificateLen)
		e2e.AddEphemeralNode(tc, network, member)
		awaitSubnetChain(tc, member, chainID)

		tc.By("issuing a certificate for an ML-DSA staking key to a second node")
		// The node signs its TLS handshake and its IP with ML-DSA.
		certPEM, keyPEM := issuingCA.IssueNodeCertWithKey(tc, "member-2", certValidity, newMLDSAKey(tc))
		pqMember, _ := memberNode(tc, certPEM, keyPEM, "member-2", subnetID)
		e2e.AddEphemeralNode(tc, network, pqMember)
		awaitSubnetChain(tc, pqMember, chainID)
	})
})

func newMLDSAKey(tc tests.TestContext) *mldsa.PrivateKey {
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(tc, err)
	return key
}
