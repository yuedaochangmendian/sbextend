package adapter

// DialFailureListener is told when a routed connection fails to dial outbound, the
// member the group resolved to.
type DialFailureListener interface {
	DialFailed(outbound Outbound, network string, err error)
}
