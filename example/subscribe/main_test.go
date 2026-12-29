package main

import (
	"errors"
	"testing"
	"time"

	"github.com/huskar-t/opcda"
	"github.com/stretchr/testify/require"
)

func TestSubscriptionRequiresData(t *testing.T) {
	ch := make(chan *opcda.DataChangeCallBackData, 1)
	require.ErrorContains(t, watch(ch, time.Millisecond, func(*opcda.DataChangeCallBackData) {}), "no data change")

	ch <- &opcda.DataChangeCallBackData{ItemClientHandles: []uint32{1}, Values: []interface{}{true}, Errors: []error{nil}}
	require.NoError(t, watch(ch, 30*time.Millisecond, func(*opcda.DataChangeCallBackData) {}))
}

func TestSubscriptionRequiresSuccessfulItem(t *testing.T) {
	itemError := errors.New("item read failed")
	for _, tc := range []struct {
		name   string
		errors []error
		values []interface{}
		ok     bool
	}{
		{"all failed", []error{itemError, itemError}, []interface{}{nil, nil}, false},
		{"missing item statuses", nil, []interface{}{nil, nil}, false},
		{"one succeeded", []error{itemError, nil}, []interface{}{nil, true}, true},
		{"successful empty value", []error{itemError, nil}, []interface{}{nil, nil}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := make(chan *opcda.DataChangeCallBackData, 1)
			ch <- &opcda.DataChangeCallBackData{
				ItemClientHandles: []uint32{1, 2},
				Values:            tc.values,
				Errors:            tc.errors,
			}
			reported := false
			err := watch(ch, 30*time.Millisecond, func(*opcda.DataChangeCallBackData) { reported = true })
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, "no data change")
			}
			require.Equal(t, tc.ok, reported)
		})
	}
}
