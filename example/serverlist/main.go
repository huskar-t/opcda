package main

import (
	"flag"
	"fmt"
	"runtime"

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
	serverInfos, err := opcda.GetOPCServers(host)
	if err != nil {
		panic(err)
	}
	for _, info := range serverInfos {
		fmt.Printf("ProgID: %s, ClsStr: %s, VerIndProgID: %s\n", info.ProgID, info.ClsStr, info.VerIndProgID)
	}
}
