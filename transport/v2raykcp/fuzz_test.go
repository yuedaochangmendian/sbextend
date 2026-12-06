package v2raykcp

import "testing"

func serializedSegmentSeed(segment Segment) []byte {
	encoded := make([]byte, segment.ByteSize())
	segment.Serialize(encoded)
	segment.Release()
	return encoded
}

func dataSegmentSeed() []byte {
	segment := NewDataSegment()
	segment.Conv = 0x1234
	segment.Timestamp = 1
	segment.Number = 2
	segment.SendingNext = 3
	_, _ = segment.Data().WriteString("seed payload")
	return serializedSegmentSeed(segment)
}

func ackSegmentSeed() []byte {
	segment := NewAckSegment()
	segment.Conv = 0x1234
	segment.ReceivingWindow = 10
	segment.ReceivingNext = 4
	segment.PutNumber(1)
	segment.PutNumber(2)
	return serializedSegmentSeed(segment)
}

func cmdOnlySegmentSeed() []byte {
	segment := NewCmdOnlySegment()
	segment.Conv = 0x1234
	segment.Cmd = CommandPing
	segment.SendingNext = 5
	segment.ReceivingNext = 6
	segment.PeerRTO = 100
	return serializedSegmentSeed(segment)
}

// FuzzSegmentDecode feeds arbitrary datagram contents to the KCP segment parser.
// It must never panic, and any accepted segment must consume exactly its own
// wire size, leaving the rest as trailing bytes.
func FuzzSegmentDecode(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0x00, 0x01, 0x01})
	data := dataSegmentSeed()
	f.Add(data)
	f.Add(data[:len(data)-1])
	f.Add(ackSegmentSeed())
	f.Add(cmdOnlySegmentSeed())
	f.Fuzz(func(t *testing.T, encoded []byte) {
		segment, extra := ReadSegment(encoded)
		if segment == nil {
			return
		}
		defer segment.Release()
		byteSize := int(segment.ByteSize())
		if byteSize < 0 {
			t.Fatalf("decoded segment reports a negative size: %d", byteSize)
		}
		if len(encoded)-len(extra) != byteSize {
			t.Fatalf("decoded %T consumed %d bytes, reports %d", segment, len(encoded)-len(extra), byteSize)
		}
	})
}
