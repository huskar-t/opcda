package main

import (
	"testing"
	"time"

	"github.com/huskar-t/opcda"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionRequiresData(t *testing.T) {
	ch := make(chan *opcda.DataChangeCallBackData, 1)
	require.ErrorContains(t, watch(ch, time.Millisecond, func(*opcda.DataChangeCallBackData) {}), "no data change")

	ch <- &opcda.DataChangeCallBackData{ItemClientHandles: []uint32{1}, Values: []interface{}{true}}
	require.NoError(t, watch(ch, 30*time.Millisecond, func(*opcda.DataChangeCallBackData) {}))
}
