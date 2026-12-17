// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package wire

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/StephenButtolph/canoto"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/ava-labs/avalanchego/proto/pb/p2p"
)

// TODO: Delete this file with proto/pb/p2p and proto/p2p/p2p.proto once no node
// runs the protobuf schema.

// requireRoundTrip checks both directions between protobuf and canoto. Canoto
// reads the bytes that a protobuf node sends for pb into the same field values.
// Protobuf reads the bytes that canoto writes for those values back as pb.
// Canoto decodes with [Unmarshal], so its limits must accept every message that
// a node sends.
func requireRoundTrip(t *testing.T, pb *p2p.Message) {
	t.Helper()

	sent, err := proto.Marshal(pb)
	require.NoError(t, err)

	var m Message
	require.NoError(t, Unmarshal(sent, &m))
	requireFieldsEqual(t, pb.ProtoReflect(), reflect.ValueOf(&m).Elem())

	got := new(p2p.Message)
	require.NoError(t, proto.Unmarshal(m.MarshalCanoto(), got))
	require.True(t, proto.Equal(pb, got))
}

// requireFieldsEqual checks that each field of pb has the same value in the
// canoto struct v, and that v has no other field set. A swapped field number
// in v changes the decoded field, and the byte round trip cannot see that.
func requireFieldsEqual(t *testing.T, pb protoreflect.Message, v reflect.Value) {
	t.Helper()

	fields := pb.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		sf, ok := canotoField(v.Type(), fd)
		require.True(t, ok, "no canoto field for %s", fd.FullName())
		field := v.FieldByIndex(sf.Index)

		switch {
		case !pb.Has(fd):
			require.True(t, field.IsZero() || (field.Kind() == reflect.Slice && field.Len() == 0), "%s is set", fd.FullName())
		case fd.IsList():
			list := pb.Get(fd).List()
			require.Equal(t, list.Len(), field.Len(), fd.FullName())
			for j := range list.Len() {
				requireValueEqual(t, fd, list.Get(j), field.Index(j))
			}
		default:
			requireValueEqual(t, fd, pb.Get(fd), field)
		}
	}
}

// canotoField returns the field of the canoto struct typ that holds fd. The
// two types pair fields by name, ignoring case and underscores.
func canotoField(typ reflect.Type, fd protoreflect.FieldDescriptor) (reflect.StructField, bool) {
	name := strings.ReplaceAll(string(fd.Name()), "_", "")
	// BlockHeader embeds ProtocolMetadata, which p2p.proto names metadata.
	if fd.FullName() == "p2p.BlockHeader.metadata" {
		name = "ProtocolMetadata"
	}

	return typ.FieldByNameFunc(func(n string) bool { return strings.EqualFold(n, name) })
}

// fits reports whether the canoto struct typ can hold every field set in pb.
// Canoto does not accept these values:
//   - an empty message in a value field
//   - fixed-length bytes that have a different length or are all zero
//   - an integer too large for its Go type
//
// Nodes never send those values, because they always set these fields to values
// of the right length and range.
func fits(pb protoreflect.Message, typ reflect.Type) bool {
	ok := true
	pb.Range(func(fd protoreflect.FieldDescriptor, val protoreflect.Value) bool {
		sf, found := canotoField(typ, fd)
		if !found {
			ok = false

			return false
		}

		if !fd.IsList() {
			ok = fitsValue(fd, val, sf.Type, false)

			return ok
		}

		list := val.List()
		for i := range list.Len() {
			if !fitsValue(fd, list.Get(i), sf.Type.Elem(), true) {
				ok = false

				return false
			}
		}

		return true
	})

	return ok
}

// fitsValue reports whether the canoto type typ can hold val, a value of fd.
// An element of a repeated field may be empty.
func fitsValue(fd protoreflect.FieldDescriptor, val protoreflect.Value, typ reflect.Type, element bool) bool {
	switch fd.Kind() {
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind:
		return !reflect.New(typ).Elem().OverflowUint(val.Uint())
	case protoreflect.BytesKind:
		if typ.Kind() != reflect.Array {
			return true
		}

		b := val.Bytes()

		return len(b) == typ.Len() && (element || !bytes.Equal(b, make([]byte, len(b))))
	case protoreflect.MessageKind:
	default:
		return true
	}

	m := val.Message()
	if typ.Kind() == reflect.Pointer {
		return fits(m, typ.Elem())
	}
	if !element && proto.Size(m.Interface()) == 0 {
		return false
	}

	return fits(m, typ)
}

// requireValueEqual checks that got holds the value val of fd.
func requireValueEqual(t *testing.T, fd protoreflect.FieldDescriptor, val protoreflect.Value, got reflect.Value) {
	t.Helper()

	switch fd.Kind() {
	case protoreflect.BoolKind:
		require.Equal(t, val.Bool(), got.Bool(), fd.FullName())
	case protoreflect.Int32Kind, protoreflect.Sint32Kind:
		require.Equal(t, val.Int(), got.Int(), fd.FullName())
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind:
		require.Equal(t, val.Uint(), got.Uint(), fd.FullName())
	case protoreflect.EnumKind:
		require.Equal(t, int64(val.Enum()), int64(got.Uint()), fd.FullName())
	case protoreflect.StringKind:
		require.Equal(t, val.String(), got.String(), fd.FullName())
	case protoreflect.BytesKind:
		require.Equal(t, val.Bytes(), got.Bytes(), fd.FullName())
	case protoreflect.MessageKind:
		if got.Kind() == reflect.Pointer {
			require.False(t, got.IsNil(), fd.FullName())
			got = got.Elem()
		}
		requireFieldsEqual(t, val.Message(), got)
	default:
		t.Fatalf("unhandled kind %v for %s", fd.Kind(), fd.FullName())
	}
}

type roundTripTest struct {
	name string
	pb   *p2p.Message
}

// roundTripTests returns one fully populated Message per message type, then
// cases with zero and empty values, which a populated message cannot reach.
func roundTripTests() []roundTripTest {
	var tests []roundTripTest
	for _, messageType := range messageTypes((*p2p.Message)(nil).ProtoReflect().Descriptor(), nil) {
		tests = append(tests, roundTripTest{
			name: "populated/" + pathName(messageType),
			pb:   populated(messageType),
		})
	}

	return append(tests, []roundTripTest{
		{
			name: "empty_message_type",
			pb:   &p2p.Message{Message: &p2p.Message_Pong{Pong: &p2p.Pong{}}},
		},
		{
			name: "message_type_with_only_zero_fields",
			pb:   &p2p.Message{Message: &p2p.Message_Ping{Ping: &p2p.Ping{Uptime: 0}}},
		},
		{
			name: "empty_optional_message_present",
			pb: &p2p.Message{
				Message: &p2p.Message_Simplex{
					Simplex: &p2p.Simplex{
						Message: &p2p.Simplex_ReplicationResponse{
							ReplicationResponse: &p2p.ReplicationResponse{
								LatestRound: &p2p.QuorumRound{},
							},
						},
					},
				},
			},
		},
		{
			name: "empty_element_in_repeated_bytes",
			pb: &p2p.Message{
				Message: &p2p.Message_Ancestors_{
					Ancestors_: &p2p.Ancestors{
						Containers: [][]byte{{}, {1}, {}},
					},
				},
			},
		},
		{
			name: "empty_message_among_repeated_messages",
			pb: &p2p.Message{
				Message: &p2p.Message_PeerList_{
					PeerList_: &p2p.PeerList{
						ClaimedIpPorts: []*p2p.ClaimedIpPort{{IpPort: 1}, {}, {IpPort: 3}},
					},
				},
			},
		},
		{
			name: "zero_scalars",
			pb: &p2p.Message{
				Message: &p2p.Message_GetAncestors{
					GetAncestors: &p2p.GetAncestors{
						ChainId: []byte{1},
					},
				},
			},
		},
		{
			name: "all_zero",
			pb:   &p2p.Message{Message: &p2p.Message_AppError{AppError: &p2p.AppError{}}},
		},
		{
			name: "repeated_uint_with_zero_element",
			pb: &p2p.Message{
				Message: &p2p.Message_Simplex{
					Simplex: &p2p.Simplex{
						Message: &p2p.Simplex_ReplicationRequest{
							ReplicationRequest: &p2p.ReplicationRequest{
								Seqs: []uint64{0, 1, 0},
							},
						},
					},
				},
			},
		},
	}...)
}

func TestRoundTrip(t *testing.T) {
	for _, tt := range roundTripTests() {
		t.Run(tt.name, func(t *testing.T) {
			requireRoundTrip(t, tt.pb)
		})
	}
}

// FuzzRoundTrip checks any Message that a protobuf node can send. It covers the
// mixes of set and zero fields that roundTripTests does not list.
func FuzzRoundTrip(f *testing.F) {
	for _, tt := range roundTripTests() {
		b, err := proto.Marshal(tt.pb)
		require.NoError(f, err)
		f.Add(b)
	}

	f.Fuzz(func(t *testing.T, b []byte) {
		// Protobuf nodes build the messages they send, so they never send
		// fields outside the schema. Canoto must not accept what protobuf
		// rejects.
		pb := new(p2p.Message)
		if err := (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, pb); err != nil {
			if Unmarshal(b, new(Message)) == nil {
				t.Fatalf("canoto accepts %x, which protobuf rejects: %v", b, err)
			}
			t.Skip()
		}
		// Protobuf writes an empty oneof field, and canoto rejects it as a zero
		// value. No node sends one, because zstd output is never empty.
		if c, ok := pb.Message.(*p2p.Message_CompressedZstd); ok && len(c.CompressedZstd) == 0 {
			t.Skip()
		}
		// Protobuf enums are int32 and canoto's EngineType is uint32, so a
		// negative value overflows. Nodes send only the defined values.
		if pb.GetGetAncestors().GetEngineType() < 0 {
			t.Skip()
		}
		// Some canoto types accept less than protobuf does, for fields that
		// nodes always set. See fits.
		if !fits(pb.ProtoReflect(), reflect.TypeFor[Message]()) {
			t.Skip()
		}
		// Nodes send no message that needs more memory than the limit, such as
		// many empty repeated messages, which protobuf accepts.
		sent, err := proto.Marshal(pb)
		require.NoError(t, err)
		if err := Unmarshal(sent, new(Message)); errors.Is(err, canoto.ErrMemoryLimitExceeded) {
			t.Skip()
		}

		requireRoundTrip(t, pb)
	})
}

// messageTypes returns the path from md to each message type under it. A path
// lists the field selected in each oneof on the way.
func messageTypes(md protoreflect.MessageDescriptor, prefix []protoreflect.FieldDescriptor) [][]protoreflect.FieldDescriptor {
	var paths [][]protoreflect.FieldDescriptor
	fields := md.Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		path := prefix
		if fd.ContainingOneof() != nil {
			path = append(slices.Clip(prefix), fd)
		}

		var below [][]protoreflect.FieldDescriptor
		if fd.Message() != nil {
			below = messageTypes(fd.Message(), path)
		}

		switch {
		case len(below) != 0:
			paths = append(paths, below...)
		case fd.ContainingOneof() != nil:
			paths = append(paths, path)
		}
	}

	return paths
}

func pathName(path []protoreflect.FieldDescriptor) string {
	names := make([]string, len(path))
	for i, fd := range path {
		names[i] = string(fd.Name())
	}

	return strings.Join(names, "/")
}

// populated returns a Message with every field set to a non-zero value. In each
// oneof, it sets the field in messageType, or the first field if messageType
// has none.
func populated(messageType []protoreflect.FieldDescriptor) *p2p.Message {
	selected := make(map[protoreflect.FullName]bool)
	for _, fd := range messageType {
		selected[fd.FullName()] = true
	}

	pb := new(p2p.Message)
	populate(pb.ProtoReflect(), reflect.TypeFor[Message](), selected)

	return pb
}

// populate sets every field of m to a value that the canoto struct typ can
// hold.
func populate(m protoreflect.Message, typ reflect.Type, selected map[protoreflect.FullName]bool) {
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if oneof := fd.ContainingOneof(); oneof != nil && fd.FullName() != selectedField(oneof, selected).FullName() {
			continue
		}

		sf, ok := canotoField(typ, fd)
		if !ok {
			panic(fmt.Sprintf("no canoto field for %s", fd.FullName()))
		}

		switch {
		case fd.IsList():
			list := m.Mutable(fd).List()
			for j := range 2 {
				list.Append(value(m, fd, sf.Type.Elem(), j+1, selected))
			}
		default:
			m.Set(fd, value(m, fd, sf.Type, 1, selected))
		}
	}
}

func selectedField(oneof protoreflect.OneofDescriptor, selected map[protoreflect.FullName]bool) protoreflect.FieldDescriptor {
	fields := oneof.Fields()
	for i := range fields.Len() {
		if selected[fields.Get(i).FullName()] {
			return fields.Get(i)
		}
	}

	return fields.Get(0)
}

// value returns a non-zero value for fd that the canoto type typ can hold. n
// tells repeated values apart.
func value(m protoreflect.Message, fd protoreflect.FieldDescriptor, typ reflect.Type, n int, selected map[protoreflect.FullName]bool) protoreflect.Value {
	num := int(fd.Number()) + n
	switch fd.Kind() {
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.Int32Kind, protoreflect.Sint32Kind:
		return protoreflect.ValueOfInt32(int32(-num))
	case protoreflect.Uint32Kind:
		return protoreflect.ValueOfUint32(uint32(num))
	case protoreflect.Uint64Kind:
		return protoreflect.ValueOfUint64(uint64(num) << 33)
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(fmt.Sprintf("s%d", num))
	case protoreflect.BytesKind:
		if typ.Kind() == reflect.Array {
			b := bytes.Repeat([]byte{byte(num)}, typ.Len())
			b[0] = byte(n)

			return protoreflect.ValueOfBytes(b)
		}

		return protoreflect.ValueOfBytes([]byte{byte(num), byte(n), 0xff})
	case protoreflect.EnumKind:
		// Value 0 is the zero value, which protobuf omits.
		return protoreflect.ValueOfEnum(fd.Enum().Values().Get(1).Number())
	case protoreflect.MessageKind:
		var child protoreflect.Message
		switch {
		case fd.IsList():
			child = m.Mutable(fd).List().NewElement().Message()
		default:
			child = m.NewField(fd).Message()
		}
		if typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		populate(child, typ, selected)

		return protoreflect.ValueOfMessage(child)
	default:
		panic(fmt.Sprintf("unhandled kind %v for %s", fd.Kind(), fd.FullName()))
	}
}
