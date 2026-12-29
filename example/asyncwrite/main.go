package main

import (
	"flag"
	"fmt"
	"log"
	"runtime"
	"time"

	"github.com/huskar-t/opcda"
	"github.com/huskar-t/opcda/com"
)

func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var host string
	flag.StringVar(&host, "host", "localhost", "OPC DA server host")
	flag.Parse()

	err := com.Initialize()
	if err != nil {
		panic(err)
	}
	defer com.Uninitialize()
	progID := "Matrikon.OPC.Simulation.1"
	tags := []string{
		"Bucket Brigade.ArrayOfReal8",
		"Bucket Brigade.ArrayOfString",
		"Bucket Brigade.Boolean",
		"Bucket Brigade.Int1",
		"Bucket Brigade.Int2",
		"Bucket Brigade.Int4",
		"Bucket Brigade.Real4",
		"Bucket Brigade.Real8",
		"Bucket Brigade.String",
		"Bucket Brigade.Time",
		"Bucket Brigade.UInt1",
		"Bucket Brigade.UInt2",
		"Bucket Brigade.UInt4",
	}
	value := []interface{}{
		[]float64{1.2, 2.3, 3.4},
		[]string{"hello", "world"},
		true,
		int8(1),
		int16(2),
		int32(3),
		float32(5.5777),
		float64(6.6777777777),
		"hello",
		time.Now(),
		uint8(7),
		uint16(8),
		uint32(9),
	}
	server, err := opcda.Connect(progID, host)
	if err != nil {
		log.Fatalf("connect to opc server failed: %s\n", err)
	}
	defer server.Disconnect()
	groups := server.GetOPCGroups()
	group, err := groups.Add("group1")
	if err != nil {
		log.Fatalf("add group failed: %s\n", err)
	}
	items := group.OPCItems()
	itemList, errs, err := items.AddItems(tags)
	if err != nil {
		log.Fatalf("add items failed: %s\n", err)
	}
	for i, err := range errs {
		if err != nil {
			log.Fatalf("add item %s failed: %s\n", tags[i], err)
		}
	}
	// Wait for the OPC server to be ready
	time.Sleep(time.Second)
	// group async write
	serverHandles := make([]uint32, len(itemList))
	for i, item := range itemList {
		serverHandles[i] = item.GetServerHandle()
	}
	ch := make(chan *opcda.WriteCompleteCallBackData, 100)
	err = group.RegisterWriteComplete(ch)
	if err != nil {
		log.Fatalf("register write complete callback failed: %s\n", err)
	}
	transID := uint32(1)
	_, errs, err = group.AsyncWrite(serverHandles, value, transID)
	if err != nil {
		log.Fatalf("async write failed: %s\n", err)
	}
	for i, err := range errs {
		if err != nil {
			log.Fatalf("async write item %s failed: %s\n", tags[i], err)
		}
	}
	completion, err := waitForWrite(ch, transID, len(serverHandles), 10*time.Second)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("write complete for transaction %d, group %d, items %v", completion.TransID, completion.GroupHandle, completion.ItemClientHandles)
}

func waitForWrite(ch <-chan *opcda.WriteCompleteCallBackData, transaction uint32, count int, timeout time.Duration) (*opcda.WriteCompleteCallBackData, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case data := <-ch:
			if data == nil {
				return nil, fmt.Errorf("write completion channel closed")
			}
			if data.TransID != transaction {
				continue
			}
			if data.MasterErr != nil {
				return nil, fmt.Errorf("async write failed: %w", data.MasterErr)
			}
			if len(data.ItemClientHandles) != count || len(data.Errors) != count {
				return nil, fmt.Errorf("expected %d item results for async write, received %d handles and %d statuses", count, len(data.ItemClientHandles), len(data.Errors))
			}
			for i, err := range data.Errors {
				if err != nil {
					return nil, fmt.Errorf("async write item %d failed: %w", data.ItemClientHandles[i], err)
				}
			}
			return data, nil
		case <-timer.C:
			return nil, fmt.Errorf("timed out waiting for async write transaction %d", transaction)
		}
	}
}
