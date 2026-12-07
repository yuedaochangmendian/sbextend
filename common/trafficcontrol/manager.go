package trafficcontrol

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/compatible"
	"github.com/sagernet/sing/common/cleanup"
	"github.com/sagernet/sing/common/observable"
	"github.com/sagernet/sing/common/x/list"

	"github.com/gofrs/uuid/v5"
)

type ConnectionEventType int

const (
	ConnectionEventNew ConnectionEventType = iota
	ConnectionEventClosed
)

type ConnectionEvent struct {
	Type     ConnectionEventType
	ID       uuid.UUID
	Metadata *TrackerMetadata
	ClosedAt time.Time
}

type TrafficCounters struct {
	UploadBytes   atomic.Int64
	DownloadBytes atomic.Int64
}

type ConnectionObserver interface {
	TrafficCounters(metadata TrackerMetadata) *TrafficCounters
	ConnectionOpened(metadata TrackerMetadata)
	ConnectionClosed(metadata TrackerMetadata)
}

type connectionObserverHolder struct {
	observer ConnectionObserver
}

const defaultClosedConnectionsLimit = 1000

var (
	_ adapter.ConnectionTracker = (*Manager)(nil)
	_ adapter.LifecycleService  = (*Manager)(nil)
)

type Manager struct {
	connections             compatible.Map[uuid.UUID, Tracker]
	closedConnectionsAccess sync.Mutex
	closedConnections       list.List[TrackerMetadata]
	closedUploadTotal       int64
	closedDownloadTotal     int64
	closedConnectionsLimit  int
	closedConnectionsTTL    time.Duration

	// Per-outbound totals for the app's per-profile traffic counters. A closed
	// connection's final bytes are folded in here once (the closed ring above only
	// serves Total()), and the live trackers are summed on read, so TotalOutbound
	// can hand out a delta without touching a connection's own counters.
	outboundTotalsAccess   sync.Mutex
	closedUploadByTag      map[string]int64
	closedDownloadByTag    map[string]int64
	uploadSeenByTag        map[string]int64
	downloadSeenByTag      map[string]int64

	eventSubscriber *observable.Subscriber[ConnectionEvent]
	eventObserver   *observable.Observer[ConnectionEvent]
	observer        atomic.Pointer[connectionObserverHolder]
}

func NewManager() *Manager {
	return &Manager{
		closedConnectionsLimit: defaultClosedConnectionsLimit,
		eventSubscriber:        observable.NewSubscriber[ConnectionEvent](256),
		closedUploadByTag:      make(map[string]int64),
		closedDownloadByTag:    make(map[string]int64),
		uploadSeenByTag:        make(map[string]int64),
		downloadSeenByTag:      make(map[string]int64),
	}
}

func (m *Manager) Name() string {
	return "traffic manager"
}

func (m *Manager) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage == adapter.StartStateInitialize {
		m.eventObserver = observable.NewObserver(m.eventSubscriber, 64)
		scope.Add(m.eventObserver.Close)
		cleaner := cleanup.Add(m.cleanupClosedConnections)
		scope.Add(func() error {
			cleaner.Close()
			return nil
		})
	}
	return nil
}

func (m *Manager) SubscribeEvents() (observable.Subscription[ConnectionEvent], <-chan struct{}, error) {
	return m.eventObserver.Subscribe()
}

func (m *Manager) UnSubscribeEvents(subscription observable.Subscription[ConnectionEvent]) {
	m.eventObserver.UnSubscribe(subscription)
}

func (m *Manager) SetConnectionObserver(observer ConnectionObserver) {
	if observer == nil {
		m.observer.Store(nil)
	} else {
		m.observer.Store(&connectionObserverHolder{observer: observer})
	}
}

func (m *Manager) SetClosedConnectionsLimit(limit int) {
	if limit < 0 {
		limit = 0
	}
	m.closedConnectionsAccess.Lock()
	m.closedConnectionsLimit = limit
	for m.closedConnections.Len() > limit {
		evicted := m.closedConnections.PopFront()
		m.closedUploadTotal += evicted.Upload.Load()
		m.closedDownloadTotal += evicted.Download.Load()
	}
	m.closedConnectionsAccess.Unlock()
}

// SetClosedConnectionsTTL protects recent history from GC cleanup. A non-positive
// TTL preserves the default behavior of clearing all closed connections on GC.
func (m *Manager) SetClosedConnectionsTTL(ttl time.Duration) {
	m.closedConnectionsAccess.Lock()
	m.closedConnectionsTTL = ttl
	m.closedConnectionsAccess.Unlock()
}

func (m *Manager) trafficCounters(metadata TrackerMetadata) *TrafficCounters {
	observer := m.observer.Load()
	if observer == nil {
		return nil
	}
	return observer.observer.TrafficCounters(metadata)
}

func (m *Manager) join(tracker Tracker) {
	metadata := tracker.Metadata()
	m.connections.Store(metadata.ID, tracker)
	observer := m.observer.Load()
	if observer != nil {
		observer.observer.ConnectionOpened(*metadata)
	}
	m.eventSubscriber.Emit(ConnectionEvent{
		Type:     ConnectionEventNew,
		ID:       metadata.ID,
		Metadata: metadata,
	})
}

func (m *Manager) leave(tracker Tracker) {
	metadata := tracker.Metadata()
	closedAt := time.Now()
	m.closedConnectionsAccess.Lock()
	_, loaded := m.connections.LoadAndDelete(metadata.ID)
	if !loaded {
		m.closedConnectionsAccess.Unlock()
		return
	}
	metadata.ClosedAt = closedAt
	metadataCopy := *metadata
	// Fold the final bytes into the per-outbound totals once, so TotalOutbound can
	// report a delta per tag without double-counting the closed ring.
	if metadataCopy.Outbound != "" {
		m.outboundTotalsAccess.Lock()
		m.closedUploadByTag[metadataCopy.Outbound] += metadataCopy.Upload.Load()
		m.closedDownloadByTag[metadataCopy.Outbound] += metadataCopy.Download.Load()
		m.outboundTotalsAccess.Unlock()
	}
	if m.closedConnectionsLimit > 0 && m.closedConnections.Len() >= m.closedConnectionsLimit {
		evicted := m.closedConnections.PopFront()
		m.closedUploadTotal += evicted.Upload.Load()
		m.closedDownloadTotal += evicted.Download.Load()
	}
	if m.closedConnectionsLimit > 0 {
		m.closedConnections.PushBack(metadataCopy)
	} else {
		m.closedUploadTotal += metadataCopy.Upload.Load()
		m.closedDownloadTotal += metadataCopy.Download.Load()
	}
	m.closedConnectionsAccess.Unlock()
	observer := m.observer.Load()
	if observer != nil {
		observer.observer.ConnectionClosed(metadataCopy)
	}
	m.eventSubscriber.Emit(ConnectionEvent{
		Type:     ConnectionEventClosed,
		ID:       metadata.ID,
		Metadata: &metadataCopy,
		ClosedAt: closedAt,
	})
}

func (m *Manager) Total() (uplinkTotal int64, downlinkTotal int64) {
	m.closedConnectionsAccess.Lock()
	defer m.closedConnectionsAccess.Unlock()
	uplinkTotal = m.closedUploadTotal
	downlinkTotal = m.closedDownloadTotal
	for element := m.closedConnections.Front(); element != nil; element = element.Next() {
		uplinkTotal += element.Value.Upload.Load()
		downlinkTotal += element.Value.Download.Load()
	}
	m.connections.Range(func(_ uuid.UUID, tracker Tracker) bool {
		metadata := tracker.Metadata()
		uplinkTotal += metadata.Upload.Load()
		downlinkTotal += metadata.Download.Load()
		return true
	})
	return
}

// TotalOutbound reports the bytes an outbound or endpoint tag carried since the
// previous call, and zeroes that tag's counters: the direction not asked for keeps
// its own pending bytes for its own read. Closed connections contribute their final
// bytes once; live ones are summed on read, so the totals stay monotonic per tag.
func (m *Manager) TotalOutbound(outbound string) (uplinkTotal int64, downlinkTotal int64) {
	m.outboundTotalsAccess.Lock()
	defer m.outboundTotalsAccess.Unlock()
	// Closed connections were folded in once at leave() and the closed ring only
	// serves Total(), so it is not summed here: the tally stays monotonic per tag
	// even while the ring evicts.
	upload := m.closedUploadByTag[outbound]
	download := m.closedDownloadByTag[outbound]
	m.connections.Range(func(_ uuid.UUID, tracker Tracker) bool {
		metadata := tracker.Metadata()
		if metadata.Outbound == outbound {
			upload += metadata.Upload.Load()
			download += metadata.Download.Load()
		}
		return true
	})
	uplinkTotal = upload - m.uploadSeenByTag[outbound]
	downlinkTotal = download - m.downloadSeenByTag[outbound]
	m.uploadSeenByTag[outbound] = upload
	m.downloadSeenByTag[outbound] = download
	return
}

func (m *Manager) ConnectionsLen() int {
	return m.connections.Len()
}

func (m *Manager) Connections() []*TrackerMetadata {
	connections := make([]*TrackerMetadata, 0, m.connections.Len())
	m.connections.Range(func(_ uuid.UUID, tracker Tracker) bool {
		connections = append(connections, tracker.Metadata())
		return true
	})
	return connections
}

func (m *Manager) ClosedConnections() []*TrackerMetadata {
	m.closedConnectionsAccess.Lock()
	values := m.closedConnections.Array()
	m.closedConnectionsAccess.Unlock()
	if len(values) == 0 {
		return nil
	}
	connections := make([]*TrackerMetadata, len(values))
	for i := range values {
		connections[i] = &values[i]
	}
	return connections
}

func (m *Manager) Connection(id uuid.UUID) Tracker {
	connection, loaded := m.connections.Load(id)
	if !loaded {
		return nil
	}
	return connection
}

func (m *Manager) CloseAllConnections() {
	m.connections.Range(func(_ uuid.UUID, tracker Tracker) bool {
		tracker.Close()
		return true
	})
}

func (m *Manager) Clear() {
	m.closedConnectionsAccess.Lock()
	defer m.closedConnectionsAccess.Unlock()
	for element := m.closedConnections.Front(); element != nil; element = element.Next() {
		m.closedUploadTotal += element.Value.Upload.Load()
		m.closedDownloadTotal += element.Value.Download.Load()
	}
	m.closedConnections.Init()
}

func (m *Manager) cleanupClosedConnections() {
	m.cleanupClosedConnectionsAt(time.Now())
}

func (m *Manager) cleanupClosedConnectionsAt(now time.Time) {
	m.closedConnectionsAccess.Lock()
	defer m.closedConnectionsAccess.Unlock()
	cutoff := now.Add(-m.closedConnectionsTTL)
	for element := m.closedConnections.Front(); element != nil; {
		next := element.Next()
		if m.closedConnectionsTTL <= 0 || element.Value.ClosedAt.Before(cutoff) {
			evicted := m.closedConnections.Remove(element)
			m.closedUploadTotal += evicted.Upload.Load()
			m.closedDownloadTotal += evicted.Download.Load()
		}
		element = next
	}
}
