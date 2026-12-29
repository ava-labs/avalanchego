// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package dilithium5fx

import "testing"

func TestInputVerifyNil(t *testing.T) {
	in := (*Input)(nil)
	if err := in.Verify(); err == nil {
		t.Fatalf("Input.Verify should have returned an error due to an nil input")
	}
}
