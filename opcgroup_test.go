package opcda

import (
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOPCGroup_SetName(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())
	err = group.SetName("test2")
	assert.NoError(t, err)
	assert.Equal(t, "test2", group.GetName())
	assert.Equal(t, groups, group.GetParent())
}

func TestOPCGroup_IsActive(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())
	assert.Equal(t, true, group.GetIsActive())
	err = group.SetIsActive(false)
	assert.NoError(t, err)
	assert.Equal(t, false, group.GetIsActive())
	err = group.SetIsActive(true)
	assert.NoError(t, err)
}

func TestOPCGroup_Handle(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())
	assert.Equal(t, uint32(1), group.GetClientHandle())
	err = group.SetClientHandle(2)
	assert.NoError(t, err)
	assert.Equal(t, uint32(2), group.GetClientHandle())
	serverHandle := group.GetServerHandle()
	assert.Greater(t, serverHandle, uint32(0))
}

func TestOPCGroup_LocaleID(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())
	localID, err := group.GetLocaleID()
	assert.NoError(t, err)
	assert.Greater(t, localID, uint32(0))
	err = group.SetLocaleID(1024)
	assert.NoError(t, err)
	localID, err = group.GetLocaleID()
	assert.NoError(t, err)
	assert.Equal(t, uint32(1024), localID)
}

func TestOPCGroup_TimeBias(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())
	timeBias, err := group.GetTimeBias()
	assert.NoError(t, err)
	assert.Equal(t, int32(0), timeBias)
	err = group.SetTimeBias(1024)
	assert.NoError(t, err)
	timeBias, err = group.GetTimeBias()
	assert.NoError(t, err)
	assert.Equal(t, int32(1024), timeBias)
}

func TestOPCGroup_Deadband(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())
	deadband, err := group.GetDeadband()
	assert.NoError(t, err)
	assert.Equal(t, float32(0), deadband)
	err = group.SetDeadband(0)
	assert.NoError(t, err)
	deadband, err = group.GetDeadband()
	assert.NoError(t, err)
	assert.Equal(t, float32(0), deadband)
}

func TestOPCGroup_UpdateRate(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())
	updateRate, err := group.GetUpdateRate()
	assert.NoError(t, err)
	assert.Equal(t, uint32(1000), updateRate)
	err = group.SetUpdateRate(5000)
	assert.NoError(t, err)
	updateRate, err = group.GetUpdateRate()
	assert.NoError(t, err)
	assert.Equal(t, uint32(5000), updateRate)
}

func TestOPCGroup_Items(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test", group.GetName())

	items := group.items
	assert.NotNil(t, items)
	items2 := group.OPCItems()
	assert.Equal(t, items, items2)
	item, err := items.AddItem(TestPropertyItem)
	assert.NoError(t, err)
	err = item.SetIsActive(true)
	assert.NoError(t, err)
}

func TestOPCGroup_SyncRead(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test_group_read")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test_group_read", group.GetName())

	items := group.items
	assert.NotNil(t, items)
	items2 := group.OPCItems()
	assert.Equal(t, items, items2)
	item, err := items.AddItem(TestSyncWriteItem)
	assert.NoError(t, err)
	match := false
	err = item.SetIsActive(true)
	assert.NoError(t, err)
	for i := 0; i < 5; i++ {
		time.Sleep(time.Second)
		status, resultErrs, err := group.SyncRead(OPC_DS_CACHE, []uint32{item.GetServerHandle()})
		assert.NoError(t, err)
		assert.Equal(t, 1, len(resultErrs))
		assert.NoError(t, resultErrs[0])
		t.Log(status[0])
		assert.Equal(t, 1, len(status))
		if status[0].Quality != uint16(192) {
			continue
		}
		value, quality, ts, err := item.Read(OPC_DS_CACHE)
		assert.NoError(t, err)
		assert.Equal(t, uint16(192), quality)
		if status[0].Timestamp != ts {
			continue
		}
		assert.Equal(t, status[0].Value, value)
		match = true
		break
	}
	assert.True(t, match)
}

func TestOPCGroup_ReadError(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test_group_read_error")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	items := group.items
	assert.NotNil(t, items)
	items2 := group.OPCItems()
	assert.Equal(t, items, items2)
	item, err := items.AddItem(TestReadErrorItem)
	assert.NoError(t, err)
	_, resultErrs, err := group.SyncRead(OPC_DS_CACHE, []uint32{item.GetServerHandle()})
	// Read operation itself should succeed, but the individual read should fail
	assert.NoError(t, err)
	assert.Equal(t, 1, len(resultErrs))
	assert.Error(t, resultErrs[0])
}

func TestOPCGroup_SyncWrite(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test_group_write")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	assert.Equal(t, "test_group_write", group.GetName())

	items := group.items
	assert.NotNil(t, items)
	item, err := items.AddItem(TestSyncWriteItem)
	assert.NoError(t, err)
	ch := make(chan *DataChangeCallBackData, 1)
	err = group.RegisterDataChange(ch)
	assert.NoError(t, err)
	var value interface{}
	for i := 0; i < 5; i++ {
		errs, err := group.SyncWrite([]uint32{item.GetServerHandle()}, []interface{}{int32(11)})
		assert.NoError(t, err)
		for _, err := range errs {
			assert.NoError(t, err)
		}
		value, _, _, err = item.Read(OPC_DS_CACHE)
		assert.NoError(t, err)
		if value == int32(11) {
			break
		}
		time.Sleep(time.Second)
	}
	assert.Equal(t, int32(11), value)
	timeout := time.NewTimer(time.Second * 5)
	defer timeout.Stop()
	for {
		select {
		case v := <-ch:
			t.Log(v)
			assert.Equal(t, 1, len(v.Qualities))
			return
		case <-timeout.C:
			t.Fatal("timeout")
		}
	}
}

func TestOPCGroup_WriteError(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test_group_write_error")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	items := group.items
	assert.NotNil(t, items)
	item, err := items.AddItem(TestWriteErrorItem)
	assert.NoError(t, err)
	ch := make(chan *DataChangeCallBackData, 1)
	err = group.RegisterDataChange(ch)
	assert.NoError(t, err)
	errs, err := group.SyncWrite([]uint32{item.GetServerHandle()}, []interface{}{int32(11)})
	assert.NoError(t, err)
	for _, err := range errs {
		assert.Error(t, err)
	}
}

func TestOPCGroup_AsyncRead(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test_group_async_read")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	ch := make(chan *ReadCompleteCallBackData, 1)
	out := make(chan *ReadCompleteCallBackData, 1)
	go func() {
		select {
		case data := <-ch:
			out <- data
		}
	}()
	err = group.RegisterReadComplete(ch)
	assert.NoError(t, err)
	items := group.items
	item, err := items.AddItem(TestBoolItem)
	assert.NoError(t, err)
	time.Sleep(time.Second)
	cancelID, errs, err := group.AsyncRead([]uint32{item.serverHandle}, 100)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(errs))
	assert.Nil(t, errs[0])
	t.Log(cancelID)
	timeout := time.NewTimer(time.Second)
	select {
	case data := <-out:
		t.Log(data)
		assert.Equal(t, group.GetClientHandle(), data.GroupHandle)
		assert.Equal(t, uint32(100), data.TransID)
		assert.Equal(t, 1, len(data.ItemClientHandles))
		assert.Equal(t, item.clientHandle, data.ItemClientHandles[0])
	case <-timeout.C:
		t.Fatal("timeout")
	}
}

func TestOPCGroup_AsyncWrite(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	assert.NoError(t, err)
	defer func() {
		err = server.Disconnect()
		assert.NoError(t, err)
	}()
	groups := server.GetOPCGroups()
	assert.NotNil(t, groups)
	group, err := groups.Add("test_group_async_write")
	assert.NoError(t, err)
	assert.NotNil(t, group)
	ch := make(chan *WriteCompleteCallBackData, 1)
	out := make(chan *WriteCompleteCallBackData, 1)
	go func() {
		select {
		case data := <-ch:
			out <- data
		}
	}()
	err = group.RegisterWriteComplete(ch)
	assert.NoError(t, err)
	items := group.items
	item, err := items.AddItem(TestAsyncWriteItem)
	assert.NoError(t, err)
	time.Sleep(time.Second)
	cancelID, errs, err := group.AsyncWrite([]uint32{item.serverHandle}, []interface{}{int32(14)}, 100)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(errs))
	assert.Nil(t, errs[0])
	t.Log(cancelID)
	timeout := time.NewTimer(time.Second)
	select {
	case data := <-out:
		t.Log(data)
		assert.Equal(t, group.GetClientHandle(), data.GroupHandle)
		assert.Equal(t, uint32(100), data.TransID)
		assert.Equal(t, 1, len(data.ItemClientHandles))
		assert.Equal(t, item.clientHandle, data.ItemClientHandles[0])
		assert.Equal(t, 1, len(data.Errors))
		assert.Nil(t, data.Errors[0])
	case <-timeout.C:
		t.Fatal("timeout")
	}
}

func TestOPCGroup_AsyncRefresh(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, server.Disconnect()) })
	group, err := server.GetOPCGroups().Add("test_group_async_refresh")
	require.NoError(t, err)
	ch := make(chan *DataChangeCallBackData, 8)
	require.NoError(t, group.RegisterDataChange(ch))
	item, err := group.OPCItems().AddItem(TestBoolItem)
	require.NoError(t, err)
	const transaction = 100
	cancelID, err := group.AsyncRefresh(OPC_DS_DEVICE, transaction)
	require.NoError(t, err)
	require.NotZero(t, cancelID)
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case data := <-ch:
			if data.TransID != transaction {
				continue
			}
			require.Equal(t, group.GetClientHandle(), data.GroupHandle)
			require.Equal(t, []uint32{item.GetClientHandle()}, data.ItemClientHandles)
			require.NoError(t, data.MasterErr)
			require.Len(t, data.Errors, 1)
			require.NoError(t, data.Errors[0])
			return
		case <-timeout.C:
			t.Fatal("timed out waiting for the refresh transaction")
		}
	}
}

func TestOPCGroup_AsyncCancel(t *testing.T) {
	server, err := Connect(TestProgID, TestHost)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, server.Disconnect()) })
	group, err := server.GetOPCGroups().Add("test_group_async_cancel")
	require.NoError(t, err)
	cancelled := make(chan *CancelCompleteCallBackData, 8)
	written := make(chan *WriteCompleteCallBackData, 8)
	require.NoError(t, group.RegisterCancelComplete(cancelled))
	require.NoError(t, group.RegisterWriteComplete(written))
	item, err := group.OPCItems().AddItem(TestAsyncWriteItem)
	require.NoError(t, err)
	timeout := time.NewTimer(10 * time.Second)
	defer timeout.Stop()

	for transaction := uint32(100); transaction < 132; transaction++ {
		id, errs, err := group.AsyncWrite([]uint32{item.GetServerHandle()}, []interface{}{int32(14)}, transaction)
		require.NoError(t, err)
		require.Len(t, errs, 1)
		require.NoError(t, errs[0])
		cancelErr := group.AsyncCancel(id)
		if cancelErr != nil {
			require.ErrorIs(t, cancelErr, syscall.Errno(0x80004005))
		}
	wait:
		for {
			select {
			case data := <-cancelled:
				if data.TransID == transaction {
					require.NoError(t, cancelErr)
					require.Equal(t, group.GetClientHandle(), data.GroupHandle)
					return
				}
			case data := <-written:
				if data.TransID == transaction {
					// A completed write can win the race with Cancel2.
					require.NoError(t, data.MasterErr)
					require.Len(t, data.Errors, 1)
					require.NoError(t, data.Errors[0])
					break wait
				}
			case <-timeout.C:
				t.Fatalf("no completion for transaction %d after Cancel2 returned %v", transaction, cancelErr)
			}
		}
	}
	t.Fatal("no asynchronous operation was cancelled")
}
