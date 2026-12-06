package v2raykcp

import (
	"sync"
	"testing"

	"github.com/sagernet/sing-box/option"
)

type discardPacketWriter struct {
	access sync.Mutex
}

func (w *discardPacketWriter) Overhead() int {
	return 0
}

func (w *discardPacketWriter) Write(payload []byte) (int, error) {
	w.access.Lock()
	defer w.access.Unlock()
	return len(payload), nil
}

func TestConnectionInputRead(t *testing.T) {
	const conversation = uint16(0x22)
	connection := NewConnection(
		ConnMetadata{Conversation: conversation},
		&discardPacketWriter{},
		nil,
		NewConfig(option.V2RayKCPOptions{}),
	)
	defer connection.SetState(StateTerminating)

	segment := NewDataSegment()
	segment.Conv = conversation
	segment.Timestamp = 1
	segment.Number = 0
	segment.SendingNext = 0
	_, _ = segment.Data().WriteString("hello kcp")
	connection.Input([]Segment{segment})

	received := make([]byte, 32)
	n, err := connection.Read(received)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if got := string(received[:n]); got != "hello kcp" {
		t.Fatalf("unexpected payload: %q", got)
	}

	foreign := NewDataSegment()
	foreign.Conv = conversation + 1
	_, _ = foreign.Data().WriteString("ignored")
	connection.Input([]Segment{foreign})
	foreign.Release()
	if connection.receivingWorker.IsDataAvailable() {
		t.Fatal("a segment for another conversation must not be buffered")
	}
}
