package dcom

import (
	"context"
	"errors"
	"net/netip"
	"sync"

	"github.com/huskar-t/opcda/internal/dcom/auth"
)

type CallbackEvent = callbackEvent

// CallbackHost serves callbacks in the supported isolated lab topology.
type CallbackHost struct{ host *callbackHost }

func NewCallbackHost(bind string, advertise netip.Addr, port uint16, credentials auth.Credentials) (*CallbackHost, error) {
	h, err := newLabCallbackHost(bind, advertise, port, credentials)
	if err != nil {
		return nil, err
	}
	return &CallbackHost{h}, nil
}

func (h *CallbackHost) Close() { h.host.close() }

type Subscription struct {
	sink *callbackExporter
	stop chan struct{}
	done chan struct{}
	once sync.Once
	err  error
}

func (s *Subscription) Events() <-chan CallbackEvent { return s.sink.events }
func (s *Subscription) Done() <-chan struct{}        { return s.done }

func (s *Subscription) Close() error {
	s.once.Do(func() { close(s.stop) })
	<-s.done
	return s.err
}

func subscribe(ctx context.Context, c opcCall, ref serverReference, h *CallbackHost, iid [16]byte) (*Subscription, error) {
	sink, err := h.host.export(iid)
	if err != nil {
		return nil, err
	}
	s := &Subscription{sink: sink, stop: make(chan struct{}), done: make(chan struct{})}
	ready := make(chan struct{})
	go func() {
		defer close(s.done)
		defer sink.close()
		s.err = c.withCallbackPoint(ctx, ref, sink, func() error {
			close(ready)
			select {
			case <-s.stop:
			case <-sink.done:
			}
			return nil
		})
	}()
	select {
	case <-ready:
		return s, nil
	case <-s.done:
		err := s.err
		for i := 0; i < cap(h.host.failures); i++ {
			select {
			case failure := <-h.host.failures:
				err = errors.Join(err, failure)
			default:
				return nil, err
			}
		}
		return nil, err
	case <-ctx.Done():
		_ = s.Close()
		return nil, ctx.Err()
	}
}

func (g *Group) Subscribe(ctx context.Context, h *CallbackHost) (*Subscription, error) {
	return useGroup(g, func(r *remoteGroup) (*Subscription, error) {
		return subscribe(ctx, r.c, r.stateRef, h, dataCallbackIID)
	})
}

func (s *Session) SubscribeShutdown(ctx context.Context, h *CallbackHost) (*Subscription, error) {
	return useSession(s, func() (*Subscription, error) {
		return subscribe(ctx, s.c, s.c.root, h, shutdownIID)
	})
}
