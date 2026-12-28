// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package cb58

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Test encoding bytes to a string and decoding back to bytes
func TestEncodeDecode(t *testing.T) {
	require := require.New(t)

	type test struct {
		bytes []byte
		str   string
	}

	id := [32]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32}
	tests := []test{
		{
			nil,
			"45PJLL",
		},
		{
			[]byte{},
			"45PJLL",
		},
		{
			[]byte{0},
			"1c7hwa",
		},
		{
			[]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 255},
			"1NVSVezva3bAtJesnUj",
		},
		{
			id[:],
			"SkB92YpWm4Q2ijQHH34cqbKkCZWszsiQgHVjtNeFF2HdvDQU",
		},
	}

	for _, test := range tests {
		// Encode the bytes
		strResult, err := Encode(test.bytes)
		require.NoError(err)
		// Make sure the string repr. is what we expected
		require.Equal(test.str, strResult)
		// Decode the string
		bytesResult, err := Decode(strResult, len(test.bytes))
		require.NoError(err)
		// Make sure we got the same bytes back
		require.True(bytes.Equal(test.bytes, bytesResult))
	}
}

func TestDecodeRejectsLongInput(t *testing.T) {
	_, err := Decode(strings.Repeat("1", 1<<16), 32)
	require.ErrorIs(t, err, ErrInputTooLong, "Decode(64 KiB string, 32)")
}

func FuzzMaxEncodedLen(f *testing.F) {
	for _, payloadLen := range []int{0, 1, 20, 32, 65, 1024} {
		f.Add(payloadLen)
	}
	f.Fuzz(func(t *testing.T, payloadLen int) {
		if payloadLen < 0 || payloadLen > 1<<12 {
			t.Skip()
		}
		data := bytes.Repeat([]byte{0xff}, payloadLen)
		str, err := Encode(data)
		require.NoError(t, err, "Encode(%d x 0xff)", payloadLen)
		require.LessOrEqual(t, len(str), MaxEncodedLen(payloadLen), "MaxEncodedLen(%d)", payloadLen)

		got, err := Decode(str, payloadLen)
		require.NoError(t, err, "Decode(longest %d-byte encoding)", payloadLen)
		require.Equal(t, data, got)
	})
}

func FuzzEncodeDecode(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte) {
		require := require.New(t)

		// Encode bytes to string
		dataStr, err := Encode(data)
		require.NoError(err)

		// Decode string to bytes
		gotData, err := Decode(dataStr, len(data))
		require.NoError(err)

		require.Equal(data, gotData)
	})
}
