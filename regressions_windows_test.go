package opcda

import (
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/huskar-t/opcda/com"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestWriteRejectsInvalidBatches(t *testing.T) {
	// Validation must finish without calling a COM interface.
	group := new(OPCGroup)
	for _, test := range []struct {
		name    string
		handles []uint32
		values  []interface{}
	}{
		{"unsupported type", []uint32{1, 2}, []interface{}{int32(3), struct{}{}}},
		{"empty", nil, nil},
		{"missing value", []uint32{1, 2}, []interface{}{int32(3)}},
		{"extra value", []uint32{1}, []interface{}{int32(3), int32(4)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.NotPanics(t, func() {
				_, err := group.SyncWrite(test.handles, test.values)
				require.Error(t, err)
				_, _, err = group.AsyncWrite(test.handles, test.values, 1)
				require.Error(t, err)
			})
		})
	}
}

func TestCancelCallbackDeliversToReadySubscriber(t *testing.T) {
	full := make(chan *CancelCompleteCallBackData, 1)
	full <- &CancelCompleteCallBackData{TransID: 1}
	ready := make(chan *CancelCompleteCallBackData, 1)
	group := &OPCGroup{cancelCompleteList: []chan *CancelCompleteCallBackData{full, ready}}
	done := make(chan struct{})
	go func() {
		group.fireCancelComplete(&CCancelCompleteCallBackData{TransID: 42})
		close(done)
	}()
	select {
	case <-done:
		require.Len(t, ready, 1)
		require.EqualValues(t, 42, (<-ready).TransID)
	case <-time.After(time.Second):
		<-full
		<-done
		t.Fatal("cancel notification to a full channel blocked dispatch to another subscriber")
	}
}

func TestRemoveAllRetainsFailedGroup(t *testing.T) {
	failure := uintptr(0x80004005)
	base := &com.IOPCServerVtbl{RemoveGroup: syscall.NewCallback(func(_, handle, force uintptr) uintptr {
		if handle == 10 && force != 0 {
			return failure
		}
		return 0x80070057
	})}
	groups := &OPCGroups{
		iServer: &com.IOPCServer{IUnknown: &com.IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(base))}},
		groups:  []*OPCGroup{{serverGroupHandle: 10}},
	}
	require.NotPanics(t, func() {
		require.ErrorIs(t, groups.RemoveAll(), syscall.Errno(failure))
	})
	require.Equal(t, 1, groups.GetCount())
}

func TestRemoveItemsRetainsItemsOnCallFailure(t *testing.T) {
	base := &com.IOPCItemMgtVtbl{RemoveItems: syscall.NewCallback(func(_, count, handles, _ uintptr) uintptr {
		if count == 1 && *(*uint32)(unsafe.Pointer(handles)) == 10 {
			return 0x80004005
		}
		return 0x80070057
	})}
	item := &OPCItem{serverHandle: 10}
	items := &OPCItems{
		itemMgt: &com.IOPCItemMgt{IUnknown: &com.IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(base))}},
		items:   []*OPCItem{item},
	}
	items.Remove([]uint32{10})
	got, err := items.GetOPCItem(10)
	require.NoError(t, err)
	require.Same(t, item, got)
}

func TestRemoveItemsKeepsOnlyFailedItems(t *testing.T) {
	alloc := windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemAlloc")
	statuses, _, _ := alloc.Call(8)
	require.NotZero(t, statuses)
	*(*[2]uint32)(unsafe.Pointer(statuses)) = [2]uint32{0, 0x80004005}
	handedOff := false
	defer func() {
		if !handedOff {
			com.CoTaskMemFree(unsafe.Pointer(statuses))
		}
	}()
	base := &com.IOPCItemMgtVtbl{RemoveItems: syscall.NewCallback(func(_, count, handles, errorsOut uintptr) uintptr {
		if count != 2 || *(*[2]uint32)(unsafe.Pointer(handles)) != [2]uint32{10, 20} {
			return 0x80070057
		}
		*(*uintptr)(unsafe.Pointer(errorsOut)) = statuses
		handedOff = true
		return 1 // S_FALSE
	})}
	items := &OPCItems{
		itemMgt: &com.IOPCItemMgt{IUnknown: &com.IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(base))}},
		items:   []*OPCItem{{serverHandle: 10}, {serverHandle: 20}},
	}
	items.Remove([]uint32{10, 20})
	require.Equal(t, 1, items.GetCount())
	_, err := items.GetOPCItem(10)
	require.Error(t, err)
	_, err = items.GetOPCItem(20)
	require.NoError(t, err)
}

func TestDisconnectReleasesInterfaceOnce(t *testing.T) {
	var released int
	vt := &com.IOPCServerVtbl{}
	vt.IUnknownVtbl.Release = syscall.NewCallback(func(uintptr) uintptr {
		released++
		return 0
	})
	server := &OPCServer{iServer: &com.IOPCServer{IUnknown: &com.IUnknown{LpVtbl: (*[1024]uintptr)(unsafe.Pointer(vt))}}}
	require.NoError(t, server.Disconnect())
	require.NoError(t, server.Disconnect())
	require.Equal(t, 1, released)
}

func TestItemOperationsRejectMismatchedSlices(t *testing.T) {
	items := &OPCItems{items: []*OPCItem{{serverHandle: 1}}}
	noTypes := []com.VT{}
	_, err := items.Validate([]string{"tag"}, &noTypes, nil)
	require.Error(t, err)

	errors := items.SetClientHandles([]uint32{1}, nil)
	require.Len(t, errors, 1)
	require.Error(t, errors[0])

	errors = items.SetDataTypes([]uint32{1}, nil)
	require.Len(t, errors, 1)
	require.Error(t, errors[0])
}

func TestCallbackRegistrationWhileDispatching(t *testing.T) {
	group := &OPCGroup{event: NewDataEventReceiver(nil, nil, nil, nil)}
	started := make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		for {
			select {
			case <-stop:
				return
			default:
				group.fireWriteComplete(&CWriteCompleteCallBackData{TransID: 1})
			}
		}
	}()
	<-started
	var subscribers []chan *WriteCompleteCallBackData
	for i := 0; i < 32; i++ {
		ch := make(chan *WriteCompleteCallBackData, 1)
		require.NoError(t, group.RegisterWriteComplete(ch))
		subscribers = append(subscribers, ch)
	}
	close(stop)
	<-done
	for _, subscriber := range subscribers {
		select {
		case <-subscriber:
		default:
		}
	}
	group.fireWriteComplete(&CWriteCompleteCallBackData{TransID: 99})
	for _, subscriber := range subscribers {
		require.Len(t, subscriber, 1)
		require.EqualValues(t, 99, (<-subscriber).TransID)
	}
}
