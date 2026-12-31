package opcda

import (
	"context"
	"errors"
	"time"

	"github.com/huskar-t/opcda/internal/dcom"
)

func (g *OPCGroup) advisePure() error {
	if g.pureSub != nil {
		return nil
	}
	host := g.parent.parent.callbacks
	if host == nil {
		return errors.New("pure Go DCOM callback listener is not configured")
	}
	ctx, cancel := pureCallContext()
	defer cancel()
	sub, err := g.pure.Subscribe(ctx, host)
	if err != nil {
		return pureError(err)
	}
	lifetime, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	g.pureSub, g.cancel, g.callbackDone = sub, stop, done
	go func() {
		defer close(done)
		for {
			select {
			case <-lifetime.Done():
				return
			case <-sub.Done():
				return
			case ev := <-sub.Events():
				g.firePureCallback(ev)
			}
		}
	}()
	return nil
}

func (g *OPCGroup) firePureCallback(ev dcom.CallbackEvent) {
	if ev.Operation == 6 {
		g.fireCancelComplete(&CCancelCompleteCallBackData{TransID: ev.Transaction, GroupHandle: ev.Group})
		return
	}
	n := len(ev.Items)
	handles, codes := make([]uint32, n), make([]int32, n)
	for i, item := range ev.Items {
		handles[i], codes[i] = item.Handle, int32(item.HRESULT)
	}
	if ev.Operation == 5 {
		g.fireWriteComplete(&CWriteCompleteCallBackData{TransID: ev.Transaction, GroupHandle: ev.Group,
			MasterErr: int32(ev.MasterError), ItemClientHandles: handles, Errors: codes})
		return
	}
	values, qualities, timestamps := make([]interface{}, n), make([]uint16, n), make([]time.Time, n)
	for i, item := range ev.Items {
		values[i], qualities[i], timestamps[i] = item.Value, item.Quality, item.Timestamp
	}
	cb := CDataChangeCallBackData{TransID: ev.Transaction, GroupHandle: ev.Group,
		MasterQuality: int32(ev.MasterQuality), MasterErr: int32(ev.MasterError),
		ItemClientHandles: handles, Values: values, Qualities: qualities, TimeStamps: timestamps, Errors: codes}
	switch ev.Operation {
	case 3:
		g.fireDataChange(&cb)
	case 4:
		read := CReadCompleteCallBackData(cb)
		g.fireReadComplete(&read)
	}
}

func (s *OPCServer) registerPureShutdown(ch chan string) error {
	if s.callbacks == nil {
		return errors.New("pure Go DCOM callback listener is not configured")
	}
	s.shutdownMu.Lock()
	defer s.shutdownMu.Unlock()
	if s.shutdown == nil {
		ctx, cancel := pureCallContext()
		defer cancel()
		sub, err := s.pure.SubscribeShutdown(ctx, s.callbacks)
		if err != nil {
			return pureError(err)
		}
		s.shutdown = sub
		lifetime, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		s.shutdownStop, s.shutdownDone = stop, done
		go func() {
			defer close(done)
			for {
				select {
				case <-lifetime.Done():
					return
				case <-sub.Done():
					return
				case event := <-sub.Events():
					s.shutdownMu.RLock()
					for _, ch := range s.shutdownChans {
						select {
						case ch <- event.Reason:
						default:
						}
					}
					s.shutdownMu.RUnlock()
				}
			}
		}()
	}
	s.shutdownChans = append(s.shutdownChans, ch)
	return nil
}

func (s *OPCServer) disconnectPure() error {
	var errs []error
	if s.shutdown != nil {
		s.shutdownStop()
		<-s.shutdownDone
		errs = append(errs, pureError(s.shutdown.Close()))
		s.shutdownChans = nil
	}
	s.groups.Lock()
	defer s.groups.Unlock()
	for _, g := range s.groups.groups {
		errs = append(errs, g.release())
	}
	s.groups.groups = nil
	return errors.Join(append(errs, pureError(s.pure.Close()))...)
}
