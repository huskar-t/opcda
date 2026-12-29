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
		"Random.ArrayOfReal8",
		"Random.ArrayOfString",
		"Random.Boolean",
		"Random.Int1",
		"Random.Int2",
		"Random.Int4",
		"Random.Int8",
		"Random.Qualities",
		"Random.Real4",
		"Random.Real8",
		"Random.String",
		"Random.Time",
		"Random.UInt1",
		"Random.UInt2",
		"Random.UInt4",
		"Random.UInt8",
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
	time.Sleep(time.Second * 2)
	ch := make(chan *opcda.DataChangeCallBackData, 100)
	if err := group.RegisterDataChange(ch); err != nil {
		log.Fatalf("register data change failed: %s", err)
	}
	if err := watch(ch, 5*time.Second, func(data *opcda.DataChangeCallBackData) {
		log.Printf("data change received, transaction id: %d, group handle: %d, master quality: %d", data.TransID, data.GroupHandle, data.MasterQuality)
		for i, handle := range data.ItemClientHandles {
			for _, item := range itemList {
				if item.GetClientHandle() == handle {
					if err := data.Errors[i]; err != nil {
						log.Printf("item %s failed: %s", item.GetItemID(), err)
					} else {
						log.Printf("item %s: %v", item.GetItemID(), data.Values[i])
					}
					break
				}
			}
		}
	}); err != nil {
		log.Fatal(err)
	}
}

func watch(ch <-chan *opcda.DataChangeCallBackData, duration time.Duration, report func(*opcda.DataChangeCallBackData)) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	received := false
	for {
		select {
		case data := <-ch:
			if data == nil {
				return fmt.Errorf("subscription closed")
			}
			if data.MasterErr != nil {
				return fmt.Errorf("subscription failed: %w", data.MasterErr)
			}
			if len(data.ItemClientHandles) != len(data.Values) || len(data.Errors) != len(data.Values) {
				continue
			}
			for _, err := range data.Errors {
				if err == nil {
					received = true
					report(data)
					break
				}
			}
		case <-timer.C:
			if !received {
				return fmt.Errorf("no data change received in %s", duration)
			}
			return nil
		}
	}
}
