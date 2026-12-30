package main

import (
	"errors"
	"testing"
	"time"

	"github.com/huskar-t/opcda"
	"github.com/stretchr/testify/require"
)

func TestWriteCompletionReportsItemFailure(t *testing.T) {
	ch := make(chan *opcda.WriteCompleteCallBackData, 1)
	refused := errors.New("write refused")
	ch <- &opcda.WriteCompleteCallBackData{TransID: 1, ItemClientHandles: []uint32{2}, Errors: []error{refused}}
	_, err := waitForWrite(ch, 1, 1, time.Second)
	require.ErrorIs(t, err, refused)
}

func TestWriteCompletionRequiresMatchingResult(t *testing.T) {
	ch := make(chan *opcda.WriteCompleteCallBackData, 2)
	ch <- &opcda.WriteCompleteCallBackData{TransID: 3, ItemClientHandles: []uint32{9}, Errors: []error{nil}}
	_, err := waitForWrite(ch, 4, 1, time.Millisecond)
	require.ErrorContains(t, err, "timed out")

	ch <- &opcda.WriteCompleteCallBackData{TransID: 4}
	_, err = waitForWrite(ch, 4, 1, time.Second)
	require.ErrorContains(t, err, "expected 1")

	ch <- &opcda.WriteCompleteCallBackData{TransID: 4, ItemClientHandles: []uint32{9}, Errors: []error{nil}}
	_, err = waitForWrite(ch, 4, 1, time.Second)
	require.NoError(t, err)
}
