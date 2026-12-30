package dcom

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func runMatrikonCallbacks(t *testing.T, open func(context.Context, [16]byte, [16]byte) (opcCall, error), exporter func() (*callbackExporter, error)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	sink, err := exporter()
	if err != nil {
		t.Fatal(err)
	}
	defer sink.close()
	c, err := open(ctx, matrikonCLSID, opcServerIID)
	if err != nil {
		t.Fatal(err)
	}
	err = c.withRegisteredGroup(ctx, []string{".SyncInt4", ".AsyncInt4"}, func(g, syncRef serverReference, items []registeredItem) error {
		if items[0].code != 0 || items[1].code != 0 {
			return fmt.Errorf("AddItems statuses: %+v", items)
		}
		h := items[0].handle
		err := c.withCallbackPoint(ctx, g, sink, func() error {
			ev, err := waitCallback(ctx, sink, onDataChange, 0)
			if err != nil {
				return err
			}
			if err := checkGoodCallback(ev, []uint32{1, 2}); err != nil {
				return err
			}
			return c.withAsyncGroup(ctx, g, func(a asyncGroup) error {
				_, codes, err := a.write(ctx, 21, []uint32{h, 0}, []interface{}{int32(891), int32(1)})
				if err != nil || !reflect.DeepEqual(codes, []uint32{0, 0xc0040001}) {
					return fmt.Errorf("AsyncWrite statuses: %x, %v", codes, err)
				}
				ev, err := waitCallback(ctx, sink, onWriteComplete, 21)
				if err != nil {
					return err
				}
				if ev.Group != 1 || ev.MasterError != 0 || len(ev.Items) != 1 || ev.Items[0].Handle != 1 || ev.Items[0].HRESULT != 0 {
					return fmt.Errorf("invalid write callback: %+v", ev)
				}
				_, codes, err = a.read(ctx, 22, []uint32{h, 0})
				if err != nil || !reflect.DeepEqual(codes, []uint32{0, 0xc0040001}) {
					return fmt.Errorf("AsyncRead statuses: %x, %v", codes, err)
				}
				ev, err = waitCallback(ctx, sink, onReadComplete, 22)
				if err != nil {
					return err
				}
				if err := checkGoodCallback(ev, []uint32{1}); err != nil {
					return err
				}
				if ev.Items[0].Value != int32(891) {
					return fmt.Errorf("read callback value: %+v", ev.Items[0])
				}
				if _, err := a.refresh(ctx, 23, ReadDevice); err != nil {
					return err
				}
				ev, err = waitCallback(ctx, sink, onDataChange, 23)
				if err != nil {
					return err
				}
				if err := checkGoodCallback(ev, []uint32{1, 2}); err != nil {
					return err
				}
				return checkCancelCallback(ctx, a, sink, items[1].handle)
			})
		})
		if err != nil {
			return err
		}
		// Make a fresh update while the group and exported sink are still
		// alive. Unadvise must have unregistered the sink on the server.
		for len(sink.events) > 0 {
			<-sink.events
		}
		values, err := encodeWriteValues([]interface{}{int32(197)})
		if err != nil {
			return err
		}
		b, err := c.invoke(ctx, syncRef.IPID, syncIOIID, 4, writeArgs([]uint32{h}, values), "Write after Unadvise")
		if err != nil {
			return err
		}
		codes, err := decodeItemErrors(b, 1)
		if err != nil || !reflect.DeepEqual(codes, []uint32{0}) {
			return fmt.Errorf("Write after Unadvise: %x, %v", codes, err)
		}
		quiet := time.NewTimer(350 * time.Millisecond)
		defer quiet.Stop()
		select {
		case ev := <-sink.events:
			return fmt.Errorf("unexpected callback after Unadvise: operation %d", ev.Operation)
		case err := <-sink.failures:
			return err
		case err := <-sink.host.failures:
			return err
		case <-quiet.C:
			return nil
		}
	})
	if err != nil {
		select {
		case detail := <-sink.host.failures:
			err = errors.Join(err, detail)
		case detail := <-sink.failures:
			err = errors.Join(err, detail)
		default:
		}
		t.Fatal(err)
	}
}

func waitCallback(ctx context.Context, sink *callbackExporter, op uint16, tx uint32) (callbackEvent, error) {
	for {
		select {
		case err := <-sink.host.failures:
			return callbackEvent{}, err
		case err := <-sink.failures:
			return callbackEvent{}, err
		case ev := <-sink.events:
			if ev.Operation == op && ev.Transaction == tx {
				return ev, nil
			}
		case <-ctx.Done():
			return callbackEvent{}, fmt.Errorf("callback operation %d transaction %d: %w", op, tx, ctx.Err())
		}
	}
}

func checkGoodCallback(ev callbackEvent, handles []uint32) error {
	if ev.Group != 1 || ev.MasterQuality != 0 || ev.MasterError != 0 || len(ev.Items) != len(handles) {
		return fmt.Errorf("unexpected callback metadata: %+v", ev)
	}
	for _, handle := range handles {
		found := false
		for _, item := range ev.Items {
			if item.Handle == handle {
				if item.Quality&0xc0 != 0xc0 || item.HRESULT != 0 || item.Timestamp.IsZero() || item.Value == nil {
					return fmt.Errorf("invalid callback value: %+v", item)
				}
				found = true
				break
			}
		}
		if !found {
			return errors.New("missing client handle in callback")
		}
	}
	return nil
}

func checkCancelCallback(ctx context.Context, a asyncGroup, sink *callbackExporter, handle uint32) error {
	// Completion and cancellation race. Stop as soon as cancellation wins.
	for tx := uint32(100); tx < 132; tx++ {
		id, codes, err := a.write(ctx, tx, []uint32{handle}, []interface{}{int32(901)})
		if err != nil || !reflect.DeepEqual(codes, []uint32{0}) {
			return fmt.Errorf("write before Cancel2: %x, %v", codes, err)
		}
		err = a.cancel(ctx, id)
		var status *ActivationError
		if err != nil && (!errors.As(err, &status) || status.Code != 0x80004005) {
			return err
		}
		for {
			select {
			case err := <-sink.failures:
				return err
			case <-ctx.Done():
				return fmt.Errorf("Cancel2 completion: %w", ctx.Err())
			case ev := <-sink.events:
				if ev.Transaction != tx {
					continue
				}
				switch ev.Operation {
				case onCancelComplete:
					if err != nil || ev.Group != 1 {
						return fmt.Errorf("invalid cancellation event: %+v, %v", ev, err)
					}
					return nil
				case onWriteComplete:
					goto completed
				}
			}
		}
	completed:
	}
	return errors.New("all asynchronous writes completed before cancellation")
}

func runMatrikonShutdown(t *testing.T, open func(context.Context, [16]byte, [16]byte) (opcCall, error), host *callbackHost, trigger, waitRestart func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	sink, err := host.export(shutdownIID)
	if err != nil {
		t.Fatal(err)
	}
	defer sink.close()
	c, err := open(ctx, matrikonCLSID, opcServerIID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.release(cleanup, c.root)
	}()
	var delivered bool
	err = c.withCallbackPoint(ctx, c.root, sink, func() error {
		if err := trigger(ctx); err != nil {
			return err
		}
		ev, err := waitCallback(ctx, sink, 3, 0)
		if err == nil {
			delivered = true
			t.Logf("ShutdownRequest received with reason %q", ev.Reason)
		}
		return err
	})
	if !delivered {
		t.Fatalf("ShutdownRequest was not delivered: %v", err)
	}
	if err != nil {
		t.Logf("Cleanup during service shutdown: %v", err)
	}
	if err := waitRestart(ctx); err != nil {
		t.Fatal(err)
	}
	stale, stopStale := context.WithTimeout(ctx, 3*time.Second)
	_, err = c.invoke(stale, c.root.IPID, opcServerIID, 6, nil, "GetStatus after shutdown")
	stopStale()
	if err == nil {
		t.Fatal("old server reference responded after service restart")
	}
	recovered, err := open(ctx, matrikonCLSID, opcServerIID)
	if err != nil {
		t.Fatal(err)
	}
	status, err := recovered.serverStatus(ctx)
	if err != nil || status.State != 1 || status.Vendor == "" {
		t.Fatalf("GetStatus after restart = %+v, %v", status, err)
	}
}
