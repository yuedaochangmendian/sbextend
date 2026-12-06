// SPDX-License-Identifier: GPL-3.0-or-later

package encryption

import (
	"encoding/binary"
	"testing"
)

func TestZeroRTTSessionCapEvictsOldest(t *testing.T) {
	instance := &ServerInstance{
		tickets:  make([][16]byte, 0, max0RTTSessions),
		sessions: make(map[[16]byte]*serverSession),
	}
	for n := 0; n < max0RTTSessions+16; n++ {
		var ticket [16]byte
		binary.BigEndian.PutUint64(ticket[:8], uint64(n))
		instance.storeSessionLocked(ticket, &serverSession{pfsKey: []byte{byte(n)}})
	}
	if len(instance.sessions) != max0RTTSessions {
		t.Fatalf("sessions = %d, want cap %d", len(instance.sessions), max0RTTSessions)
	}
	if len(instance.tickets) != max0RTTSessions {
		t.Fatalf("tickets = %d, want cap %d", len(instance.tickets), max0RTTSessions)
	}
	var oldest [16]byte
	if _, loaded := instance.sessions[oldest]; loaded {
		t.Fatal("the oldest ticket must be evicted")
	}
	var newest [16]byte
	binary.BigEndian.PutUint64(newest[:8], uint64(max0RTTSessions+15))
	if _, loaded := instance.sessions[newest]; !loaded {
		t.Fatal("the newest ticket must be retained")
	}
}
