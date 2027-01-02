// Copyright (C) 2019, Ava Labs, Inc. All rights reserved.
// See the file LICENSE for licensing terms.

package rpc

import (
	"context"
	"errors"
	"sync"

	"github.com/ava-labs/libevm/core"
	"github.com/ava-labs/libevm/core/types"
	"github.com/ava-labs/libevm/event"
	"github.com/ava-labs/libevm/rpc"
	"go.uber.org/zap"

	"github.com/ava-labs/avalanchego/utils/logging"
)

func (b *backend) SubscribeNewTxsEvent(ch chan<- core.NewTxsEvent) event.Subscription {
	return b.Set.Pool.SubscribeTransactions(ch, true)
}

// A number of subscriptions don't make sense in SAE so are no-ops. The lack of
// reorgs makes chain-side and log-removal events impossible. As "pending"
// refers to accepted but not executed blocks, pending logs are an oxymoron.

func (*backend) SubscribeChainSideEvent(chan<- core.ChainSideEvent) event.Subscription {
	return newNoopSubscription()
}

func (*backend) SubscribeRemovedLogsEvent(chan<- core.RemovedLogsEvent) event.Subscription {
	return newNoopSubscription()
}

func (*backend) SubscribePendingLogsEvent(chan<- []*types.Log) event.Subscription {
	return newNoopSubscription()
}

type noopSubscription struct {
	once sync.Once
	err  chan error
}

func newNoopSubscription() *noopSubscription {
	return &noopSubscription{
		err: make(chan error),
	}
}

func (s *noopSubscription) Err() <-chan error {
	return s.err
}

func (s *noopSubscription) Unsubscribe() {
	s.once.Do(func() {
		close(s.err)
	})
}

var (
	// subscriptionBuffer is the number of events that a single `eth_subscribe`
	// subscription can have outstanding before it is dropped for being too slow.
	//
	// It is a variable only to allow for testing.
	subscriptionBuffer = 1024
	errSlowSubscriber  = errors.New("subscriber too slow")
)

// droppable subscribes to `source` and relays all events to `out`, without
// ever blocking the source another goroutine. If `out` is full then the
// returned subscription ends, reporting [errSlowSubscriber]. The capacity of
// `out` therefore defines how far behind its reader can fall, and MUST be
// non-zero.
func droppable[T any](source func(chan T) (event.Subscription, error), out chan<- T) (event.Subscription, error) {
	in := make(chan T)
	src, err := source(in)
	if err != nil {
		return nil, err
	}
	return event.NewSubscription(func(quit <-chan struct{}) error {
		// Both [event.FeedOf] and [filters.EventSystem] subscriptions unblock
		// a concurrent send on `in` when unsubscribing.
		defer src.Unsubscribe()
		for {
			select {
			case v := <-in:
				select {
				case out <- v:
				default:
					return errSlowSubscriber
				}
			case err := <-src.Err():
				return err
			case <-quit:
				return nil
			}
		}
	}), nil
}

// subscribe creates an [rpc.Subscription] that is notified of every event from
// `source`, which is wrapped with [droppable] such that a slow reader of the
// connection can't block the source. If the reader falls too far behind then
// its subscription stops receiving notifications.
//
// The `notify` function converts a single event into any number of
// notifications, each sent by calling `send`, and SHOULD propagate any error
// that `send` returns.
func subscribe[T any](
	ctx context.Context,
	log logging.Logger,
	source func(chan T) (event.Subscription, error),
	notify func(send func(any) error, _ T) error,
) (*rpc.Subscription, error) {
	notifier, supported := rpc.NotifierFromContext(ctx)
	if !supported {
		return &rpc.Subscription{}, rpc.ErrNotificationsUnsupported
	}

	events := make(chan T, subscriptionBuffer)
	src, err := droppable(source, events)
	if err != nil {
		return nil, err
	}

	sub := notifier.CreateSubscription()
	send := func(data any) error {
		return notifier.Notify(sub.ID, data)
	}

	go func() {
		defer src.Unsubscribe()
		for {
			select {
			case e := <-events:
				if err := notify(send, e); err != nil {
					log.Debug("Dropping RPC subscription during notification", zap.Error(err))
					return
				}
			case err := <-src.Err():
				log.Debug("Dropping RPC subscription due to source error", zap.Error(err))
				return
			case <-sub.Err(): //nolint:errcheck // client unsubscribed
				return
			case <-notifier.Closed(): // connection dropped
				return
			}
		}
	}()
	return sub, nil
}
