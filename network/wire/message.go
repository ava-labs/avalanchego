// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

// Package wire defines the p2p wire messages as canoto structs.
//
// The encoding is the same as the protobuf p2p schema of earlier releases, so do
// not change or reuse a field or reserved number in this package. Canoto accepts
// only one canonical encoding, so it rejects these encodings that protobuf-go
// accepts:
//   - unknown fields
//   - out-of-order or duplicate fields
//   - explicit zero values
//   - unpacked repeated scalars
//
// A node that does not know a new field drops every message that has it. To add
// a field, first add it to the schema on all nodes. Send it only after a
// network upgrade activates.
//
// Chain IDs are []byte, not [ids.ID], because the P-Chain ID is all zeros and a
// protobuf node sends it as 32 zero bytes. Canoto rejects an explicit zero in a
// fixed-length field that is not repeated, so an [ids.ID] chain ID would drop
// every P-Chain message from a protobuf node.
package wire

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/StephenButtolph/canoto"

	"github.com/ava-labs/avalanchego/ids"
	"github.com/ava-labs/avalanchego/utils/constants"
	"github.com/ava-labs/avalanchego/utils/crypto/bls"

	simplexwire "github.com/ava-labs/avalanchego/graft/simplex/wire"
)

//go:generate go tool canoto --format-oneof-type={struct}Type --format-oneof-unset={struct}TypeUnset --format-oneof-field={struct}Type{field} $GOFILE

// Unmarshal decodes b into m. Unlike [Message.UnmarshalCanoto], it limits the
// memory and the nesting depth that decoding can use, so it is safe for
// bytes from a peer.
func Unmarshal(b []byte, m *Message) error {
	const (
		// memoryLimit applies to each call, so a compressed message gets the
		// full limit again when its contents are decoded. Canoto charges a
		// message's in-memory size, which is larger than its wire size, so a
		// limit equal to the max message size would reject an honest message
		// near that size. Twice the max message size leaves room for the
		// difference.
		memoryLimit = 2 * constants.DefaultMaxMessageSize

		// depthLimit is a safety check. No message type contains itself, so
		// the types already limit nesting. The deepest message, a Simplex
		// replication response, has 6 levels.
		depthLimit = 8
	)

	_, err := m.UnmarshalCanotoFrom(canoto.Reader{
		B:               b,
		MemoryRemaining: memoryLimit,
		DepthLimit:      depthLimit,
	})

	return err
}

// Message is the envelope for every p2p message, and at most one of its fields
// is set.
type Message struct {
	// CompressedZstd holds a zstd-compressed [Message] whose set field is not
	// CompressedZstd.
	CompressedZstd []byte `canoto:"bytes,2,Message" json:",omitempty"`

	// Network messages.
	Ping        *Ping        `canoto:"pointer,11,Message" json:",omitempty"`
	Pong        *Pong        `canoto:"pointer,12,Message" json:",omitempty"`
	Handshake   *Handshake   `canoto:"pointer,13,Message" json:",omitempty"`
	GetPeerList *GetPeerList `canoto:"pointer,35,Message" json:",omitempty"`
	PeerList    *PeerList    `canoto:"pointer,14,Message" json:",omitempty"`

	// State-sync messages.
	GetStateSummaryFrontier *GetStateSummaryFrontier `canoto:"pointer,15,Message" json:",omitempty"`
	StateSummaryFrontier    *StateSummaryFrontier    `canoto:"pointer,16,Message" json:",omitempty"`
	GetAcceptedStateSummary *GetAcceptedStateSummary `canoto:"pointer,17,Message" json:",omitempty"`
	AcceptedStateSummary    *AcceptedStateSummary    `canoto:"pointer,18,Message" json:",omitempty"`

	// Bootstrapping messages.
	GetAcceptedFrontier *GetAcceptedFrontier `canoto:"pointer,19,Message" json:",omitempty"`
	AcceptedFrontier    *AcceptedFrontier    `canoto:"pointer,20,Message" json:",omitempty"`
	GetAccepted         *GetAccepted         `canoto:"pointer,21,Message" json:",omitempty"`
	Accepted            *Accepted            `canoto:"pointer,22,Message" json:",omitempty"`
	GetAncestors        *GetAncestors        `canoto:"pointer,23,Message" json:",omitempty"`
	Ancestors           *Ancestors           `canoto:"pointer,24,Message" json:",omitempty"`

	// Consensus messages.
	Get       *Get       `canoto:"pointer,25,Message" json:",omitempty"`
	Put       *Put       `canoto:"pointer,26,Message" json:",omitempty"`
	PushQuery *PushQuery `canoto:"pointer,27,Message" json:",omitempty"`
	PullQuery *PullQuery `canoto:"pointer,28,Message" json:",omitempty"`
	Chits     *Chits     `canoto:"pointer,29,Message" json:",omitempty"`

	// App messages.
	AppRequest  *AppRequest  `canoto:"pointer,30,Message" json:",omitempty"`
	AppResponse *AppResponse `canoto:"pointer,31,Message" json:",omitempty"`
	AppGossip   *AppGossip   `canoto:"pointer,32,Message" json:",omitempty"`
	AppError    *AppError    `canoto:"pointer,34,Message" json:",omitempty"`

	// Simplex messages.
	Simplex *simplexwire.Simplex `canoto:"pointer,36,Message" json:",omitempty"`

	// Do not use field numbers 1 and 37, because earlier releases reserve them.
	canotoData canotoData_Message
}

var _ fmt.Stringer = (*Message)(nil)

// String returns m as JSON.
func (m *Message) String() string {
	return jsonString(m)
}

// jsonString encodes m as JSON. It returns a placeholder instead of an error,
// because [fmt.Stringer] cannot return one.
func jsonString(m any) string {
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Sprintf("<unprintable %T: %v>", m, err)
	}

	return string(b)
}

// Ping reports a peer's perceived uptime percentage.
type Ping struct {
	// Uptime is the percentage on the primary network, from 0 to 100.
	Uptime uint32 `canoto:"uint,1" json:",omitempty"`

	// Do not use field number 2, because earlier releases reserve it.
	canotoData canotoData_Ping
}

var _ fmt.Stringer = (*Ping)(nil)

// String returns p as JSON.
func (p *Ping) String() string {
	return jsonString(p)
}

// Pong responds to a [Ping].
type Pong struct {
	// Do not use field numbers 1 and 2, because earlier releases reserve them.
	canotoData canotoData_Pong
}

var _ fmt.Stringer = (*Pong)(nil)

// String returns p as JSON.
func (p *Pong) String() string {
	return jsonString(p)
}

// Handshake is the first message that a node sends to a peer on a new
// connection.
type Handshake struct {
	NetworkID uint32 `canoto:"uint,1" json:",omitempty"`
	// MyTime is the Unix timestamp when the sender created the message.
	MyTime uint64 `canoto:"uint,2"  json:",omitempty"`
	IPAddr []byte `canoto:"bytes,3" json:",omitempty"`
	IPPort uint32 `canoto:"uint,4"  json:",omitempty"`
	// UpgradeTime is the Unix timestamp, in seconds, of the most recently
	// scheduled network upgrade, which may be in the past.
	UpgradeTime   uint64 `canoto:"uint,5" json:",omitempty"`
	IPSigningTime uint64 `canoto:"uint,6" json:",omitempty"`
	// IPNodeIDSig signs the IP and port at IPSigningTime with the TLS key.
	IPNodeIDSig []byte `canoto:"bytes,7" json:",omitempty"`
	// TrackedSubnets can be []ids.ID, unlike the chain IDs, because canoto
	// accepts an all-zero entry in a repeated field. Each entry must still have
	// 32 bytes, which honest nodes always send.
	TrackedSubnets []ids.ID    `canoto:"repeated fixed bytes,8" json:",omitempty"`
	Client         Client      `canoto:"value,9"                json:",omitzero"`
	SupportedACPs  []uint32    `canoto:"repeated uint,10"       json:",omitempty"`
	ObjectedACPs   []uint32    `canoto:"repeated uint,11"       json:",omitempty"`
	KnownPeers     BloomFilter `canoto:"value,12"               json:",omitzero"`
	// IPBLSSig signs the IP and port at IPSigningTime with the BLS key.
	IPBLSSig [bls.SignatureLen]byte `canoto:"fixed bytes,13" json:",omitzero"`
	// AllSubnets is true if the sender tracks all subnets.
	AllSubnets bool `canoto:"bool,14" json:",omitempty"`

	canotoData canotoData_Handshake
}

var _ fmt.Stringer = (*Handshake)(nil)

// String returns h as JSON.
func (h *Handshake) String() string {
	return jsonString(h)
}

// Client describes a peer's p2p client, which nodes use to check compatibility.
type Client struct {
	Name  string `canoto:"string,1" json:",omitempty"`
	Major uint32 `canoto:"uint,2"   json:",omitempty"`
	Minor uint32 `canoto:"uint,3"   json:",omitempty"`
	Patch uint32 `canoto:"uint,4"   json:",omitempty"`

	canotoData canotoData_Client
}

// SaltLen is the length of a [BloomFilter] salt.
const SaltLen = 32

// BloomFilter is a Bloom filter with a random salt, which prevents consistent
// hash collisions.
type BloomFilter struct {
	Filter []byte        `canoto:"bytes,1"       json:",omitempty"`
	Salt   [SaltLen]byte `canoto:"fixed bytes,2" json:",omitzero"`

	canotoData canotoData_BloomFilter
}

// ClaimedIPPort contains the metadata needed to connect to a peer.
type ClaimedIPPort struct {
	X509Certificate []byte `canoto:"bytes,1" json:",omitempty"`
	IPAddr          []byte `canoto:"bytes,2" json:",omitempty"`
	IPPort          uint32 `canoto:"uint,3"  json:",omitempty"`
	Timestamp       uint64 `canoto:"uint,4"  json:",omitempty"`
	Signature       []byte `canoto:"bytes,5" json:",omitempty"`
	// TxID is unused. Nodes send [ids.Empty] here, and no node reads it.
	//
	// TODO: Replace TxID with a reserved field number 6 after canoto can skip
	// unknown fields. Until then, removing it makes a node reject every
	// PeerList from a node that sends it.
	TxID []byte `canoto:"bytes,6" json:",omitempty"`

	canotoData canotoData_ClaimedIPPort
}

// GetPeerList asks for validator IPs that are not in KnownPeers.
type GetPeerList struct {
	KnownPeers BloomFilter `canoto:"value,1" json:",omitzero"`
	AllSubnets bool        `canoto:"bool,2"  json:",omitempty"`

	canotoData canotoData_GetPeerList
}

var _ fmt.Stringer = (*GetPeerList)(nil)

// String returns g as JSON.
func (g *GetPeerList) String() string {
	return jsonString(g)
}

// PeerList contains network-level metadata for a set of validators.
type PeerList struct {
	ClaimedIPPorts []ClaimedIPPort `canoto:"repeated value,1" json:",omitempty"`

	canotoData canotoData_PeerList
}

var _ fmt.Stringer = (*PeerList)(nil)

// String returns p as JSON.
func (p *PeerList) String() string {
	return jsonString(p)
}

// GetStateSummaryFrontier requests a peer's most recently accepted state
// summary.
type GetStateSummaryFrontier struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline uint64 `canoto:"uint,3" json:",omitempty"`

	canotoData canotoData_GetStateSummaryFrontier
}

var _ fmt.Stringer = (*GetStateSummaryFrontier)(nil)

// String returns g as JSON.
func (g *GetStateSummaryFrontier) String() string {
	return jsonString(g)
}

// GetChainID returns ChainID.
func (g *GetStateSummaryFrontier) GetChainID() []byte {
	return g.ChainID
}

// GetDeadline returns Deadline.
func (g *GetStateSummaryFrontier) GetDeadline() uint64 {
	return g.Deadline
}

// GetRequestID returns RequestID.
func (g *GetStateSummaryFrontier) GetRequestID() uint32 {
	return g.RequestID
}

// StateSummaryFrontier responds to a [GetStateSummaryFrontier].
type StateSummaryFrontier struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	Summary   []byte `canoto:"bytes,3" json:",omitempty"`

	canotoData canotoData_StateSummaryFrontier
}

var _ fmt.Stringer = (*StateSummaryFrontier)(nil)

// String returns s as JSON.
func (s *StateSummaryFrontier) String() string {
	return jsonString(s)
}

// GetChainID returns ChainID.
func (s *StateSummaryFrontier) GetChainID() []byte {
	return s.ChainID
}

// GetRequestID returns RequestID.
func (s *StateSummaryFrontier) GetRequestID() uint32 {
	return s.RequestID
}

// GetAcceptedStateSummary requests the state summaries at a set of heights.
type GetAcceptedStateSummary struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline uint64   `canoto:"uint,3"          json:",omitempty"`
	Heights  []uint64 `canoto:"repeated uint,4" json:",omitempty"`

	canotoData canotoData_GetAcceptedStateSummary
}

var _ fmt.Stringer = (*GetAcceptedStateSummary)(nil)

// String returns g as JSON.
func (g *GetAcceptedStateSummary) String() string {
	return jsonString(g)
}

// GetChainID returns ChainID.
func (g *GetAcceptedStateSummary) GetChainID() []byte {
	return g.ChainID
}

// GetDeadline returns Deadline.
func (g *GetAcceptedStateSummary) GetDeadline() uint64 {
	return g.Deadline
}

// GetRequestID returns RequestID.
func (g *GetAcceptedStateSummary) GetRequestID() uint32 {
	return g.RequestID
}

// AcceptedStateSummary responds to a [GetAcceptedStateSummary].
type AcceptedStateSummary struct {
	ChainID    []byte   `canoto:"bytes,1"                json:",omitempty"`
	RequestID  uint32   `canoto:"uint,2"                 json:",omitempty"`
	SummaryIDs []ids.ID `canoto:"repeated fixed bytes,3" json:",omitempty"`

	canotoData canotoData_AcceptedStateSummary
}

var _ fmt.Stringer = (*AcceptedStateSummary)(nil)

// String returns a as JSON.
func (a *AcceptedStateSummary) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *AcceptedStateSummary) GetChainID() []byte {
	return a.ChainID
}

// GetRequestID returns RequestID.
func (a *AcceptedStateSummary) GetRequestID() uint32 {
	return a.RequestID
}

// GetAcceptedFrontier requests a peer's accepted frontier.
type GetAcceptedFrontier struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline uint64 `canoto:"uint,3" json:",omitempty"`

	// Do not use field number 4, because earlier releases reserve it.
	canotoData canotoData_GetAcceptedFrontier
}

var _ fmt.Stringer = (*GetAcceptedFrontier)(nil)

// String returns g as JSON.
func (g *GetAcceptedFrontier) String() string {
	return jsonString(g)
}

// GetChainID returns ChainID.
func (g *GetAcceptedFrontier) GetChainID() []byte {
	return g.ChainID
}

// GetDeadline returns Deadline.
func (g *GetAcceptedFrontier) GetDeadline() uint64 {
	return g.Deadline
}

// GetRequestID returns RequestID.
func (g *GetAcceptedFrontier) GetRequestID() uint32 {
	return g.RequestID
}

// AcceptedFrontier responds to a [GetAcceptedFrontier].
type AcceptedFrontier struct {
	ChainID     []byte `canoto:"bytes,1"       json:",omitempty"`
	RequestID   uint32 `canoto:"uint,2"        json:",omitempty"`
	ContainerID ids.ID `canoto:"fixed bytes,3" json:",omitzero"`

	canotoData canotoData_AcceptedFrontier
}

var _ fmt.Stringer = (*AcceptedFrontier)(nil)

// String returns a as JSON.
func (a *AcceptedFrontier) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *AcceptedFrontier) GetChainID() []byte {
	return a.ChainID
}

// GetRequestID returns RequestID.
func (a *AcceptedFrontier) GetRequestID() uint32 {
	return a.RequestID
}

// GetAccepted asks which of ContainerIDs a peer has accepted.
type GetAccepted struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline     uint64   `canoto:"uint,3"                 json:",omitempty"`
	ContainerIDs []ids.ID `canoto:"repeated fixed bytes,4" json:",omitempty"`

	// Do not use field number 5, because earlier releases reserve it.
	canotoData canotoData_GetAccepted
}

var _ fmt.Stringer = (*GetAccepted)(nil)

// String returns g as JSON.
func (g *GetAccepted) String() string {
	return jsonString(g)
}

// GetChainID returns ChainID.
func (g *GetAccepted) GetChainID() []byte {
	return g.ChainID
}

// GetDeadline returns Deadline.
func (g *GetAccepted) GetDeadline() uint64 {
	return g.Deadline
}

// GetRequestID returns RequestID.
func (g *GetAccepted) GetRequestID() uint32 {
	return g.RequestID
}

// Accepted responds to a [GetAccepted].
type Accepted struct {
	ChainID      []byte   `canoto:"bytes,1"                json:",omitempty"`
	RequestID    uint32   `canoto:"uint,2"                 json:",omitempty"`
	ContainerIDs []ids.ID `canoto:"repeated fixed bytes,3" json:",omitempty"`

	canotoData canotoData_Accepted
}

var _ fmt.Stringer = (*Accepted)(nil)

// String returns a as JSON.
func (a *Accepted) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *Accepted) GetChainID() []byte {
	return a.ChainID
}

// GetRequestID returns RequestID.
func (a *Accepted) GetRequestID() uint32 {
	return a.RequestID
}

// EngineType is the consensus engine a request is for.
type EngineType uint32

// The values of [EngineType].
const (
	EngineTypeUnspecified EngineType = 0
	EngineTypeDAG         EngineType = 1
	EngineTypeChain       EngineType = 2
)

// String returns the protobuf enum name that earlier releases use.
func (e EngineType) String() string {
	switch e {
	case EngineTypeUnspecified:
		return "ENGINE_TYPE_UNSPECIFIED"
	case EngineTypeDAG:
		return "ENGINE_TYPE_DAG"
	case EngineTypeChain:
		return "ENGINE_TYPE_CHAIN"
	default:
		return strconv.FormatUint(uint64(e), 10)
	}
}

// GetAncestors requests a container and its ancestors.
type GetAncestors struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline    uint64     `canoto:"uint,3"        json:",omitempty"`
	ContainerID ids.ID     `canoto:"fixed bytes,4" json:",omitzero"`
	EngineType  EngineType `canoto:"uint,5"        json:",omitempty"`

	canotoData canotoData_GetAncestors
}

var _ fmt.Stringer = (*GetAncestors)(nil)

// String returns g as JSON.
func (g *GetAncestors) String() string {
	return jsonString(g)
}

// GetChainID returns ChainID.
func (g *GetAncestors) GetChainID() []byte {
	return g.ChainID
}

// GetDeadline returns Deadline.
func (g *GetAncestors) GetDeadline() uint64 {
	return g.Deadline
}

// GetEngineType returns EngineType.
func (g *GetAncestors) GetEngineType() EngineType {
	return g.EngineType
}

// GetRequestID returns RequestID.
func (g *GetAncestors) GetRequestID() uint32 {
	return g.RequestID
}

// Ancestors responds to a [GetAncestors].
type Ancestors struct {
	ChainID    []byte   `canoto:"bytes,1"          json:",omitempty"`
	RequestID  uint32   `canoto:"uint,2"           json:",omitempty"`
	Containers [][]byte `canoto:"repeated bytes,3" json:",omitempty"`

	canotoData canotoData_Ancestors
}

var _ fmt.Stringer = (*Ancestors)(nil)

// String returns a as JSON.
func (a *Ancestors) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *Ancestors) GetChainID() []byte {
	return a.ChainID
}

// GetRequestID returns RequestID.
func (a *Ancestors) GetRequestID() uint32 {
	return a.RequestID
}

// Get requests a container.
type Get struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline    uint64 `canoto:"uint,3"        json:",omitempty"`
	ContainerID ids.ID `canoto:"fixed bytes,4" json:",omitzero"`

	// Do not use field number 5, because earlier releases reserve it.
	canotoData canotoData_Get
}

var _ fmt.Stringer = (*Get)(nil)

// String returns g as JSON.
func (g *Get) String() string {
	return jsonString(g)
}

// GetChainID returns ChainID.
func (g *Get) GetChainID() []byte {
	return g.ChainID
}

// GetDeadline returns Deadline.
func (g *Get) GetDeadline() uint64 {
	return g.Deadline
}

// GetRequestID returns RequestID.
func (g *Get) GetRequestID() uint32 {
	return g.RequestID
}

// Put responds to a [Get].
type Put struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	Container []byte `canoto:"bytes,3" json:",omitempty"`

	canotoData canotoData_Put
}

var _ fmt.Stringer = (*Put)(nil)

// String returns p as JSON.
func (p *Put) String() string {
	return jsonString(p)
}

// GetChainID returns ChainID.
func (p *Put) GetChainID() []byte {
	return p.ChainID
}

// GetRequestID returns RequestID.
func (p *Put) GetRequestID() uint32 {
	return p.RequestID
}

// PushQuery sends a container and asks for the peer's preference.
type PushQuery struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline        uint64 `canoto:"uint,3"  json:",omitempty"`
	Container       []byte `canoto:"bytes,4" json:",omitempty"`
	RequestedHeight uint64 `canoto:"uint,6"  json:",omitempty"`

	// Do not use field number 5, because earlier releases reserve it.
	canotoData canotoData_PushQuery
}

var _ fmt.Stringer = (*PushQuery)(nil)

// String returns p as JSON.
func (p *PushQuery) String() string {
	return jsonString(p)
}

// GetChainID returns ChainID.
func (p *PushQuery) GetChainID() []byte {
	return p.ChainID
}

// GetDeadline returns Deadline.
func (p *PushQuery) GetDeadline() uint64 {
	return p.Deadline
}

// GetRequestID returns RequestID.
func (p *PushQuery) GetRequestID() uint32 {
	return p.RequestID
}

// PullQuery asks for the peer's preference.
type PullQuery struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline        uint64 `canoto:"uint,3"        json:",omitempty"`
	ContainerID     ids.ID `canoto:"fixed bytes,4" json:",omitzero"`
	RequestedHeight uint64 `canoto:"uint,6"        json:",omitempty"`

	// Do not use field number 5, because earlier releases reserve it.
	canotoData canotoData_PullQuery
}

var _ fmt.Stringer = (*PullQuery)(nil)

// String returns p as JSON.
func (p *PullQuery) String() string {
	return jsonString(p)
}

// GetChainID returns ChainID.
func (p *PullQuery) GetChainID() []byte {
	return p.ChainID
}

// GetDeadline returns Deadline.
func (p *PullQuery) GetDeadline() uint64 {
	return p.Deadline
}

// GetRequestID returns RequestID.
func (p *PullQuery) GetRequestID() uint32 {
	return p.RequestID
}

// Chits responds to a [PushQuery] or [PullQuery].
type Chits struct {
	ChainID             []byte `canoto:"bytes,1"       json:",omitempty"`
	RequestID           uint32 `canoto:"uint,2"        json:",omitempty"`
	PreferredID         ids.ID `canoto:"fixed bytes,3" json:",omitzero"`
	AcceptedID          ids.ID `canoto:"fixed bytes,4" json:",omitzero"`
	PreferredIDAtHeight ids.ID `canoto:"fixed bytes,5" json:",omitzero"`
	AcceptedHeight      uint64 `canoto:"uint,6"        json:",omitempty"`

	canotoData canotoData_Chits
}

var _ fmt.Stringer = (*Chits)(nil)

// String returns c as JSON.
func (c *Chits) String() string {
	return jsonString(c)
}

// GetChainID returns ChainID.
func (c *Chits) GetChainID() []byte {
	return c.ChainID
}

// GetRequestID returns RequestID.
func (c *Chits) GetRequestID() uint32 {
	return c.RequestID
}

// AppRequest is a VM-defined request.
type AppRequest struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	// Deadline is the request timeout in nanoseconds.
	Deadline uint64 `canoto:"uint,3"  json:",omitempty"`
	AppBytes []byte `canoto:"bytes,4" json:",omitempty"`

	canotoData canotoData_AppRequest
}

var _ fmt.Stringer = (*AppRequest)(nil)

// String returns a as JSON.
func (a *AppRequest) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *AppRequest) GetChainID() []byte {
	return a.ChainID
}

// GetDeadline returns Deadline.
func (a *AppRequest) GetDeadline() uint64 {
	return a.Deadline
}

// GetRequestID returns RequestID.
func (a *AppRequest) GetRequestID() uint32 {
	return a.RequestID
}

// AppResponse responds to an [AppRequest].
type AppResponse struct {
	ChainID   []byte `canoto:"bytes,1" json:",omitempty"`
	RequestID uint32 `canoto:"uint,2"  json:",omitempty"`
	AppBytes  []byte `canoto:"bytes,3" json:",omitempty"`

	canotoData canotoData_AppResponse
}

var _ fmt.Stringer = (*AppResponse)(nil)

// String returns a as JSON.
func (a *AppResponse) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *AppResponse) GetChainID() []byte {
	return a.ChainID
}

// GetRequestID returns RequestID.
func (a *AppResponse) GetRequestID() uint32 {
	return a.RequestID
}

// AppError reports that an [AppRequest] failed.
type AppError struct {
	ChainID      []byte `canoto:"bytes,1"  json:",omitempty"`
	RequestID    uint32 `canoto:"uint,2"   json:",omitempty"`
	ErrorCode    int32  `canoto:"int,3"    json:",omitempty"`
	ErrorMessage string `canoto:"string,4" json:",omitempty"`

	canotoData canotoData_AppError
}

var _ fmt.Stringer = (*AppError)(nil)

// String returns a as JSON.
func (a *AppError) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *AppError) GetChainID() []byte {
	return a.ChainID
}

// GetRequestID returns RequestID.
func (a *AppError) GetRequestID() uint32 {
	return a.RequestID
}

// AppGossip is a VM-defined gossip message.
type AppGossip struct {
	ChainID  []byte `canoto:"bytes,1" json:",omitempty"`
	AppBytes []byte `canoto:"bytes,2" json:",omitempty"`

	canotoData canotoData_AppGossip
}

var _ fmt.Stringer = (*AppGossip)(nil)

// String returns a as JSON.
func (a *AppGossip) String() string {
	return jsonString(a)
}

// GetChainID returns ChainID.
func (a *AppGossip) GetChainID() []byte {
	return a.ChainID
}
