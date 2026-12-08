// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package membership

import (
	"crypto/mldsa"
	"encoding/base64"

	"github.com/onsi/ginkgo/v2"
	"github.com/stretchr/testify/require"

	"github.com/ava-labs/avalanchego/config"
	"github.com/ava-labs/avalanchego/staking"
	"github.com/ava-labs/avalanchego/staking/stakingtest"
	"github.com/ava-labs/avalanchego/tests"
	"github.com/ava-labs/avalanchego/tests/fixture/e2e"
	"github.com/ava-labs/avalanchego/tests/fixture/tmpnet"
	"github.com/ava-labs/avalanchego/utils/units"
	"github.com/ava-labs/avalanchego/vms/example/xsvm/cmd/issue/transfer"

	xsvmapi "github.com/ava-labs/avalanchego/vms/example/xsvm/api"
)

// Serial for the same reason as [Membership]: the private network adds five
// nodes beside the shared one.
var _ = ginkgo.Describe("[Membership ML-DSA]", ginkgo.Label("membership"), ginkgo.Serial, func() {
	tc := e2e.NewTestContext()
	require := require.New(tc)

	ginkgo.It("admits nodes whose certificates a post-quantum CA signed to a subnet whose validators stake with ML-DSA keys", func() {
		tc.By("minting an ML-DSA membership CA and an ML-DSA intermediate that issues node certificates")
		membershipCA := stakingtest.NewRootCAWithKey(tc, caCommonName, certValidity, newMLDSAKey(tc))
		issuingCA := membershipCA.NewIntermediateCAWithKey(tc, issuingCACommonName, certValidity, newMLDSAKey(tc))

		validators := make([]*tmpnet.Node, validatorCount)
		for i := range validators {
			validators[i] = newMLDSAValidator(tc)
		}
		network, privateSubnet := startPrivateSubnet(tc, "avalanchego-e2e-membership-mldsa", membershipCA, validators)
		var (
			subnetID = privateSubnet.SubnetID
			chain    = privateSubnet.Chains[0]
			chainID  = chain.ChainID
		)

		tc.By("accepting transfers in blocks the validators sign with ML-DSA")
		recipient := e2e.NewPrivateKey(tc).Address()
		// The block that forks the chain from genesis is unsigned, so the
		// second transfer is the one whose block a validator signs.
		for range 2 {
			status, err := transfer.Transfer(tc.DefaultContext(), &transfer.Config{
				URI:        validators[0].GetAccessibleURI(),
				ChainID:    chainID,
				AssetID:    chainID,
				Amount:     units.Schmeckle,
				To:         recipient,
				PrivateKey: chain.PreFundedKey,
			})
			require.NoError(err)
			for _, node := range validators {
				require.NoError(xsvmapi.AwaitTxAccepted(
					tc.DefaultContext(),
					xsvmapi.NewClient(node.GetAccessibleURI(), chainID.String()),
					chain.PreFundedKey.Address(),
					status.Nonce,
					pollInterval,
				))
			}
		}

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

// newMLDSAValidator returns a node with a self-signed certificate for an ML-DSA
// staking key, so the proposervm blocks it builds carry an ML-DSA signature.
func newMLDSAValidator(tc tests.TestContext) *tmpnet.Node {
	certPEM, keyPEM, err := staking.NewCertAndKeyBytesWithKey(newMLDSAKey(tc))
	require.NoError(tc, err)
	node := tmpnet.NewNode()
	node.Flags[config.StakingCertContentKey] = base64.StdEncoding.EncodeToString(certPEM)
	node.Flags[config.StakingTLSKeyContentKey] = base64.StdEncoding.EncodeToString(keyPEM)
	require.NoError(tc, node.EnsureKeys())
	return node
}

func newMLDSAKey(tc tests.TestContext) *mldsa.PrivateKey {
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	require.NoError(tc, err)
	return key
}
