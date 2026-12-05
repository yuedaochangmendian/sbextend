//go:build with_utls

// SPDX-License-Identifier: GPL-3.0-or-later
//
// Ported from MiChongs/sing-box (branch xiaobaf14g-testing,
// https://github.com/MiChongs/sing-box), derived in part from XTLS REALITY
// (https://github.com/XTLS/REALITY, MPL-2.0). Adapted to throneproj/sing-box
// alpha.16. See the repository NOTICE for provenance, licenses and modifications.

package tls

// verificationServerName returns the name used for certificate verification when
// certificate_server_name support is not compiled in. Ported from MiChongs reality.
func (c *UTLSClientConfig) verificationServerName() string {
	return c.serverName
}
