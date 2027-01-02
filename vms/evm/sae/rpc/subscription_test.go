// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package rpc

import (
	"errors"
	"testing"

	"github.com/ava-labs/libevm/event"
	"github.com/stretchr/testify/require"
)

// feedSource wraps subscription creation for an event feed for easy use with [droppable].
func feedSource[T any](feed *event.FeedOf[T]) func(chan T) (event.Subscription, error) {
	return func(ch chan T) (event.Subscription, error) {
		return feed.Subscribe(ch), nil
	}
}

// TestDroppableRelays checks the happy case - events are relayed in order.
func TestDroppableRelays(t *testing.T) {
	var feed event.FeedOf[int]
	const n = 8
	out := make(chan int, n)
	sub, err := droppable(feedSource(&feed), out)
	require.NoError(t, err, "droppable()")
	defer sub.Unsubscribe()

	for i := range n {
		sentTo := feed.Send(i)
		require.Equalf(t, 1, sentTo, "event %d sent to subscribers", i)
	}
	for i := range n {
		require.Equalf(t, i, <-out, "event %d", i)
	}
	select {
	case err := <-sub.Err():
		t.Fatalf("Subscription ended with all events read; err = %v", err)
	default:
	}
}

// TestDroppableDropsSlowSubscriber checks that a slow subscriber is dropped
// when its buffer is full. All other subscribers are unaffected.
func TestDroppableDropsSlowSubscriber(t *testing.T) {
	var feed event.FeedOf[int]

	// A regular subscriber to the same feed MUST be unaffected.
	const largeBuffer = 5
	other := make(chan int, largeBuffer)
	otherSub := feed.Subscribe(other)
	defer otherSub.Unsubscribe()

	const smallBuffer = 2
	out := make(chan int, smallBuffer) // never read
	sub, err := droppable(feedSource(&feed), out)
	require.NoError(t, err, "droppable()")
	defer sub.Unsubscribe()

	for i := range smallBuffer + 1 {
		sentTo := feed.Send(i)
		require.Equalf(t, 2, sentTo, "event %d sent to subscribers", i)
	}
	require.ErrorIs(t, <-sub.Err(), errSlowSubscriber, "Subscription error after overflowing buffer")
	_, open := <-sub.Err()
	require.False(t, open, "Subscription error channel open after being dropped")

	for i := smallBuffer + 1; i < largeBuffer; i++ {
		sentTo := feed.Send(i)
		require.Equalf(t, 1, sentTo, "event %d sent to subscribers", i)
	}
	for i := range largeBuffer {
		require.Equalf(t, i, <-other, "event %d received by other subscriber", i)
	}
	require.Len(t, out, smallBuffer, "events buffered for dropped subscriber")
}

func TestDroppableUnsubscribe(t *testing.T) {
	var feed event.FeedOf[int]
	out := make(chan int, 1)
	sub, err := droppable(feedSource(&feed), out)
	require.NoError(t, err, "droppable()")

	sentTo := feed.Send(0)
	require.Equal(t, 1, sentTo, "event 0 sent to subscribers")
	sub.Unsubscribe()

	err, open := <-sub.Err()
	require.NoError(t, err, "Subscription error after Unsubscribe()")
	require.False(t, open, "Subscription error channel open after Unsubscribe()")
	sentTo = feed.Send(1)
	require.Zero(t, sentTo, "event 1 sent to subscribers")
}

type stubSubscription struct {
	err chan error
}

func (s stubSubscription) Err() <-chan error { return s.err }
func (stubSubscription) Unsubscribe()        {}

// TestDroppablePropagatesSubscribingError checks that an error returned while
// subscribing is propagated.
func TestDroppablePropagatesSubscribingError(t *testing.T) {
	errTest := errors.New("source failed")

	_, err := droppable(func(chan int) (event.Subscription, error) {
		return nil, errTest
	}, make(chan int, 1))
	require.ErrorIs(t, err, errTest, "droppable()")
}

// TestDroppablePropagatesSubscriptionError checks that an error returned by
// the subscription is propagated.
func TestDroppablePropagatesSubscriptionError(t *testing.T) {
	errTest := errors.New("subscription failed")

	src := stubSubscription{make(chan error, 1)}
	sub, err := droppable(func(chan int) (event.Subscription, error) {
		return src, nil
	}, make(chan int, 1))
	require.NoError(t, err, "droppable()")
	defer sub.Unsubscribe()

	src.err <- errTest
	require.ErrorIs(t, <-sub.Err(), errTest, "Subscription error")
}
