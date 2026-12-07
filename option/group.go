package option

import "github.com/sagernet/sing/common/json/badoption"

type SelectorOutboundOptions struct {
	GroupCommonOption
	Default                   string `json:"default,omitempty" reference:"outbound"`
	InterruptExistConnections bool   `json:"interrupt_exist_connections,omitempty"`
}

type URLTestOutboundOptions struct {
	GroupCommonOption
	URL                       string                 `json:"url,omitempty"`
	Interval                  badoption.Duration     `json:"interval,omitempty"`
	Tolerance                 uint16                 `json:"tolerance,omitempty"`
	IdleTimeout               badoption.Duration     `json:"idle_timeout,omitempty"`
	InterruptExistConnections bool                   `json:"interrupt_exist_connections,omitempty"`
	Fallback                  URLTestFallbackOptions `json:"fallback,omitempty"`
	ExpectedStatus            string                 `json:"expected_status,omitempty"`
}

type GroupCommonOption struct {
	Outbounds        []string                   `json:"outbounds" reference:"outbound"`
	Providers        []string                   `json:"providers" reference:"provider"`
	Exclude          *badoption.Regexp          `json:"exclude,omitempty"`
	Include          *badoption.Regexp          `json:"include,omitempty"`
	IncludeType      badoption.Listable[string] `json:"include_type,omitempty"`
	ExcludeType      badoption.Listable[string] `json:"exclude_type,omitempty"`
	IncludeTransport badoption.Listable[string] `json:"include_transport,omitempty"`
	ExcludeTransport badoption.Listable[string] `json:"exclude_transport,omitempty"`
	Network          NetworkList                `json:"network,omitempty"`
	UseAllProviders  bool                       `json:"use_all_providers,omitempty"`
	Hidden           bool                       `json:"hidden,omitempty"`
	Icon             string                     `json:"icon,omitempty"`
}

type URLTestFallbackOptions struct {
	Enabled  bool               `json:"enabled,omitempty"`
	MaxDelay badoption.Duration `json:"max_delay,omitempty"`
}

type LoadBalanceOutboundOptions struct {
	GroupCommonOption
	URL         string             `json:"url,omitempty"`
	Interval    badoption.Duration `json:"interval,omitempty"`
	IdleTimeout badoption.Duration `json:"idle_timeout,omitempty"`
	TTL         badoption.Duration `json:"ttl,omitempty"`
	Strategy    string             `json:"strategy,omitempty"`
}

type NestedOutboundOptions struct {
	SelectorOutboundOptions
	Detour string `json:"detour,omitempty" reference:"outbound"`
}

// AutoSelectorOutboundOptions configures the auto selector: a urltest group
// built for large member sets (hundreds), with sampled health tracking, inline
// dial failover and local-outage immunity.
//
// The order of Outbounds is meaningful: it is taken as the initial ranking
// prior, so a caller that already ranked its servers gets a good pick from the
// very first probe instead of waiting for a full sweep.
type AutoSelectorOutboundOptions struct {
	Outbounds []string `json:"outbounds"`

	URL string `json:"url,omitempty"`
	// ConnectivityURL is fetched *without* the proxy to tell a dead local
	// network apart from dead servers.
	ConnectivityURL string `json:"connectivity_url,omitempty"`
	// Upstream is the outbound every member dials through when the group sits
	// behind a fixed hop in a chain.
	Upstream string `json:"upstream,omitempty"`

	// Interval is the probe period of the active tier; BenchInterval rotates
	// every remaining member through much more slowly.
	Interval      badoption.Duration `json:"interval,omitempty"`
	BenchInterval badoption.Duration `json:"bench_interval,omitempty"`
	ActiveSize    int                `json:"active_size,omitempty"`
	Sampling      int                `json:"sampling,omitempty"`
	Timeout       badoption.Duration `json:"timeout,omitempty"`
	Concurrency   int                `json:"concurrency,omitempty"`

	// WatchInterval is how often the *selected* member alone is re-probed,
	// independent of Interval.
	WatchInterval badoption.Duration `json:"watch_interval,omitempty"`

	// Warm restores the health the caller recorded the last time this selector
	// ran.
	Warm []AutoSelectorWarmEntry `json:"warm,omitempty"`

	// Pinned restores a member the user chose by hand (see SelectOutbound).
	Pinned string `json:"pinned,omitempty"`

	// Tolerance is the stickiness margin in milliseconds.
	Tolerance     uint16               `json:"tolerance,omitempty"`
	MaxRTT        badoption.Duration   `json:"max_rtt,omitempty"`
	FailTolerance float64              `json:"fail_tolerance,omitempty"`
	Baselines     []badoption.Duration `json:"baselines,omitempty"`
	Expected      int                  `json:"expected,omitempty"`

	// Strategy "priority" uses the highest-priority healthy member instead of the
	// best measured one.
	Strategy string `json:"strategy,omitempty"`
	// Tiers orders members for the priority strategy, most preferred first.
	Tiers          [][]string         `json:"tiers,omitempty"`
	FailbackChecks int                `json:"failback_checks,omitempty"`
	FailbackDelay  badoption.Duration `json:"failback_delay,omitempty"`
	// Deprecated: ignored; moving back up never interrupts.
	FailbackInterrupt bool `json:"failback_interrupt,omitempty"`

	// Balance spreads traffic over the qualified set instead of pinning the
	// single best member. Disabled by default.
	Balance         bool               `json:"balance,omitempty"`
	BalanceMode     string             `json:"balance_mode,omitempty"`
	BalanceInterval badoption.Duration `json:"balance_interval,omitempty"`

	DialRetries               int  `json:"dial_retries,omitempty"`
	InterruptExistConnections bool `json:"interrupt_exist_connections,omitempty"`

	Passive *AutoSelectorPassiveOptions `json:"passive,omitempty"`
}

// AutoSelectorPassiveOptions scores members on the connections they carry, not
// only on probes.
type AutoSelectorPassiveOptions struct {
	Enabled bool `json:"enabled,omitempty"`
	// SiteMemory is how long a site keeps the member that last answered it, and
	// avoids one that failed it. Zero means one hour.
	SiteMemory badoption.Duration `json:"site_memory,omitempty"`
}

// AutoSelectorWarmEntry is one member's health carried over from a previous run.
type AutoSelectorWarmEntry struct {
	Tag string `json:"tag"`
	// RTT in milliseconds; 0 means the member was known to be failing.
	RTT uint16 `json:"rtt"`
	// Seconds since the measurement was taken.
	Age uint32 `json:"age,omitempty"`
}

