// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package subnets

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/snow/consensus/simplex"
	"github.com/ava-labs/avalanchego/snow/consensus/snowball"
	"github.com/ava-labs/avalanchego/utils/set"
)

var (
	errAllowedNodesWhenMembershipNotRequired = errors.New("allowedNodes can only be set when requireMembership is true")
	errNoParametersSet                       = errors.New("consensus config must have either snowball or simplex parameters set")
	ErrTooManyConsensusParameters            = errors.New("only one of consensusParameters, snowParameters, or simplexParameters can be set")
)

// TODO: Remove the yaml tags here and in the snowball and simplex parameters,
// they are not in use.
type Config struct {
	// RequireMembership indicates that this Subnet's Chains are available only to its members: the
	// subnet validators, the nodes in [AllowedNodes] and the peers its membership CA certifies.
	// No chain related messages will go out to non-members, and messages received from them are dropped.
	RequireMembership bool `json:"requireMembership" yaml:"requireMembership"`
	// AllowedNodes is the set of node IDs that are members of this Subnet without validating it. It
	// can only be set when RequireMembership is enabled.
	AllowedNodes set.Set[ids.NodeID] `json:"allowedNodes" yaml:"allowedNodes"`

	// MembershipCAPath is the path to a PEM file holding one or more root
	// certificates. A peer whose staking certificate chain verifies against one
	// of them is a member of this Subnet, whether or not it validates it.
	// Unlike [AllowedNodes], admitting a member edits no other node's config.
	// Nothing in a certificate names a Subnet, so the roots must be this
	// Subnet's alone. At most one of MembershipCAPath and MembershipCAContent
	// may be set.
	MembershipCAPath string `json:"membershipCAPath" yaml:"membershipCAPath"`
	// MembershipCAContent inlines the same root certificates as PEM text.
	MembershipCAContent []string `json:"membershipCAContent" yaml:"membershipCAContent"`
	// MembershipCRLPath is the path to a PEM file of revocation lists issued
	// under the membership CA. A certificate they revoke grants no membership,
	// which evicts a member before its certificate expires. It requires a
	// membership CA. At most one of MembershipCRLPath and MembershipCRLContent
	// may be set.
	MembershipCRLPath string `json:"membershipCRLPath" yaml:"membershipCRLPath"`
	// MembershipCRLContent inlines the same revocation lists as PEM text.
	MembershipCRLContent []string `json:"membershipCRLContent" yaml:"membershipCRLContent"`

	// Deprecated: Use either SnowParameters or SimplexParameters instead.
	ConsensusParameters *snowball.Parameters `json:"consensusParameters" yaml:"consensusParameters"`

	SnowParameters    *snowball.Parameters `json:"snowParameters"    yaml:"snowParameters"`
	SimplexParameters *simplex.Parameters  `json:"simplexParameters" yaml:"simplexParameters"`

	// ProposerNumHistoricalBlocks is the number of historical snowman++ blocks
	// this node will index per chain. If set to 0, the node will index all
	// snowman++ blocks.
	//
	// Note: The last accepted block is not considered a historical block. This
	// prevents the user from only storing the last accepted block, which can
	// never be safe due to the non-atomic commits between the proposervm
	// database and the innerVM's database.
	//
	// Invariant: This value must be set such that the proposervm never needs to
	// rollback more blocks than have been deleted. On startup, the proposervm
	// rolls back its accepted chain to match the innerVM's accepted chain. If
	// the innerVM is not persisting its last accepted block quickly enough, the
	// database can become corrupted.
	//
	// TODO: Move this flag once the proposervm is configurable on a per-chain
	// basis.
	ProposerNumHistoricalBlocks uint64 `json:"proposerNumHistoricalBlocks" yaml:"proposerNumHistoricalBlocks"`
}

// UnmarshalJSON also accepts validatorOnly, the deprecated name of
// requireMembership. Both can be set, because older versions silently ignore
// requireMembership, and either one is enough to keep the Subnet private.
func (c *Config) UnmarshalJSON(b []byte) error {
	type plain Config // drops this method, which would otherwise call itself
	parsed := struct {
		*plain
		ValidatorOnly bool `json:"validatorOnly"`
	}{plain: (*plain)(c)}
	if err := json.Unmarshal(b, &parsed); err != nil {
		return err
	}
	if parsed.ValidatorOnly {
		fmt.Printf("Config %s has been deprecated, %s\n", "validatorOnly", "Use requireMembership instead, and keep both until every node of the Subnet supports it")
		c.RequireMembership = true
	}
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ValidConsensusConfiguration ensures that at most one consensus parameter type is set.
// If none are set, then the default snowball parameters will be used for SnowParameters.
func (c *Config) ValidConsensusConfiguration() error {
	numSet := boolToInt(c.SimplexParameters != nil) +
		boolToInt(c.SnowParameters != nil) +
		boolToInt(c.ConsensusParameters != nil)
	if numSet > 1 {
		return ErrTooManyConsensusParameters
	}
	return nil
}

func (c *Config) ValidParameters() error {
	if !c.RequireMembership && c.AllowedNodes.Len() > 0 {
		return errAllowedNodesWhenMembershipNotRequired
	}
	if err := c.validMembership(); err != nil {
		return err
	}

	if c.SnowParameters != nil {
		return c.SnowParameters.Verify()
	}
	if c.SimplexParameters != nil {
		return c.SimplexParameters.Verify()
	}

	return errNoParametersSet
}
