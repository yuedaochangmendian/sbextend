package v2rayxhttp

import (
	"context"
	"io"
	"testing"
)

func TestUploadQueueOrdersPacketsBySequence(t *testing.T) {
	queue := newUploadQueue(8)
	defer queue.Close()
	for _, packetToPush := range []packet{
		{seq: 2, payload: []byte("two")},
		{seq: 0, payload: []byte("zero")},
		{seq: 1, payload: []byte("one")},
	} {
		if err := queue.push(context.Background(), packetToPush); err != nil {
			t.Fatalf("push seq %d: %v", packetToPush.seq, err)
		}
	}

	var received []byte
	for i := 0; i < 3; i++ {
		buffer := make([]byte, 16)
		n, err := queue.Read(buffer)
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if n == 0 {
			t.Fatalf("read %d returned no data", i)
		}
		received = append(received, buffer[:n]...)
	}
	if string(received) != "zeroonetwo" {
		t.Fatalf("packets were not reassembled by sequence: %q", received)
	}
}

func TestUploadQueueDropsDuplicateSequence(t *testing.T) {
	queue := newUploadQueue(8)
	defer queue.Close()
	if err := queue.push(context.Background(), packet{seq: 0, payload: []byte("zero")}); err != nil {
		t.Fatal(err)
	}
	if err := queue.push(context.Background(), packet{seq: 0, payload: []byte("duplicate")}); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 16)
	n, err := queue.Read(buffer)
	if err != nil {
		t.Fatal(err)
	}
	if string(buffer[:n]) != "zero" {
		t.Fatalf("unexpected first packet: %q", buffer[:n])
	}
	// The duplicate is below nextSeq and must be dropped without blocking.
	n, err = queue.Read(buffer)
	if err != nil {
		t.Fatalf("duplicate read: %v", err)
	}
	if n != 0 {
		t.Fatalf("duplicate sequence was delivered: %q", buffer[:n])
	}
}

func TestUploadQueueCloseCancelsReadAndPush(t *testing.T) {
	queue := newUploadQueue(2)
	if err := queue.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := queue.Read(make([]byte, 4)); err != io.EOF {
		t.Fatalf("read after close must return EOF, got %v", err)
	}
	if err := queue.push(context.Background(), packet{payload: []byte("late")}); err == nil {
		t.Fatal("push after close must fail")
	}
}
