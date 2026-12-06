package v2raykcp

import (
	"bytes"
	"slices"
	"testing"
)

func serializeSegment(t *testing.T, segment Segment) []byte {
	t.Helper()
	encoded := make([]byte, segment.ByteSize())
	segment.Serialize(encoded)
	return encoded
}

func rejectSegmentPrefixes(t *testing.T, encoded []byte, description string) {
	t.Helper()
	for length := 0; length < len(encoded); length++ {
		segment, extra := ReadSegment(encoded[:length])
		if segment != nil {
			segment.Release()
			t.Fatalf("%d-byte prefix of a %d-byte %s must be rejected", length, len(encoded), description)
		}
		if extra != nil {
			t.Fatalf("%d-byte prefix of a %s returned trailing data", length, description)
		}
	}
}

func TestReadSegmentDataRoundTripAndBounds(t *testing.T) {
	segment := NewDataSegment()
	defer segment.Release()
	segment.Conv = 0x1234
	segment.Option = SegmentOptionClose
	segment.Timestamp = 0x01020304
	segment.Number = 7
	segment.SendingNext = 9
	_, _ = segment.Data().WriteString("payload")
	encoded := serializeSegment(t, segment)

	decoded, extra := ReadSegment(encoded)
	if decoded == nil {
		t.Fatal("a complete data segment must decode")
	}
	defer decoded.Release()
	if len(extra) != 0 {
		t.Fatalf("unexpected trailing bytes: %d", len(extra))
	}
	dataSegment, loaded := decoded.(*DataSegment)
	if !loaded {
		t.Fatalf("decoded data segment has type %T", decoded)
	}
	if dataSegment.Conv != segment.Conv || dataSegment.Option != segment.Option ||
		dataSegment.Timestamp != segment.Timestamp || dataSegment.Number != segment.Number ||
		dataSegment.SendingNext != segment.SendingNext {
		t.Fatalf("decoded header mismatch: %+v", dataSegment)
	}
	if !bytes.Equal(dataSegment.Data().Bytes(), []byte("payload")) {
		t.Fatalf("decoded payload mismatch: %q", dataSegment.Data().Bytes())
	}

	rejectSegmentPrefixes(t, encoded, "data segment")

	// A declared payload length larger than the data actually present must be rejected.
	overstated := slices.Clone(encoded)
	overstated[16] = 0xff
	overstated[17] = 0xff
	if decoded, _ := ReadSegment(overstated); decoded != nil {
		decoded.Release()
		t.Fatal("an overstated payload length must be rejected")
	}
}

func TestReadSegmentAckRoundTripAndBounds(t *testing.T) {
	segment := NewAckSegment()
	segment.Conv = 0x4321
	segment.ReceivingWindow = 100
	segment.ReceivingNext = 5
	segment.Timestamp = 6
	segment.PutNumber(1)
	segment.PutNumber(2)
	segment.PutNumber(3)
	encoded := serializeSegment(t, segment)

	decoded, extra := ReadSegment(encoded)
	if decoded == nil {
		t.Fatal("a complete ack segment must decode")
	}
	defer decoded.Release()
	if len(extra) != 0 {
		t.Fatalf("unexpected trailing bytes: %d", len(extra))
	}
	ackSegment, loaded := decoded.(*AckSegment)
	if !loaded {
		t.Fatalf("decoded ack segment has type %T", decoded)
	}
	if ackSegment.Conv != segment.Conv || ackSegment.ReceivingWindow != segment.ReceivingWindow ||
		ackSegment.ReceivingNext != segment.ReceivingNext || ackSegment.Timestamp != segment.Timestamp {
		t.Fatalf("decoded header mismatch: %+v", ackSegment)
	}
	if !slices.Equal(ackSegment.NumberList, []uint32{1, 2, 3}) {
		t.Fatalf("decoded ack numbers mismatch: %v", ackSegment.NumberList)
	}

	rejectSegmentPrefixes(t, encoded, "ack segment")

	// The number count claims entries that are not present.
	overstated := slices.Clone(encoded)
	overstated[16] = 200
	if decoded, _ := ReadSegment(overstated); decoded != nil {
		decoded.Release()
		t.Fatal("an overstated ack count must be rejected")
	}
}

func TestReadSegmentCmdOnlyRoundTripAndBounds(t *testing.T) {
	segment := NewCmdOnlySegment()
	segment.Conv = 0xbeef
	segment.Cmd = CommandPing
	segment.Option = SegmentOptionClose
	segment.SendingNext = 11
	segment.ReceivingNext = 12
	segment.PeerRTO = 100
	encoded := serializeSegment(t, segment)

	decoded, extra := ReadSegment(encoded)
	if decoded == nil {
		t.Fatal("a complete cmd-only segment must decode")
	}
	defer decoded.Release()
	if len(extra) != 0 {
		t.Fatalf("unexpected trailing bytes: %d", len(extra))
	}
	cmdSegment, loaded := decoded.(*CmdOnlySegment)
	if !loaded {
		t.Fatalf("decoded cmd-only segment has type %T", decoded)
	}
	if cmdSegment.Conv != segment.Conv || cmdSegment.Cmd != segment.Cmd ||
		cmdSegment.Option != segment.Option || cmdSegment.SendingNext != segment.SendingNext ||
		cmdSegment.ReceivingNext != segment.ReceivingNext || cmdSegment.PeerRTO != segment.PeerRTO {
		t.Fatalf("decoded header mismatch: %+v", cmdSegment)
	}

	rejectSegmentPrefixes(t, encoded, "cmd-only segment")
}

func TestReadSegmentKeepsTrailingBytes(t *testing.T) {
	segment := NewCmdOnlySegment()
	segment.Conv = 1
	segment.Cmd = CommandPing
	endoded := append(serializeSegment(t, segment), []byte{0xaa, 0xbb}...)
	decoded, extra := ReadSegment(endoded)
	if decoded == nil {
		t.Fatal("a cmd-only segment followed by trailing bytes must decode")
	}
	decoded.Release()
	if !bytes.Equal(extra, []byte{0xaa, 0xbb}) {
		t.Fatalf("trailing bytes were not returned: %x", extra)
	}
}
