//go:build with_utls

package tls

// verificationServerName returns the name used for certificate verification when
// certificate_server_name support is not compiled in. Ported from MiChongs reality.
func (c *UTLSClientConfig) verificationServerName() string {
	return c.serverName
}
