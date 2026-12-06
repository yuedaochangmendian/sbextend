# mKCP `security` is obfuscation, not encryption

This fork keeps the v2ray-core mKCP wire format byte-for-byte so an mKCP client can talk to
any v2ray/Xray/sing-box peer. That compatibility constrains what `security` can mean:

- **No `seed`** — packets are framed with an *unkeyed* FNV-1a checksum. Anyone on path can
  read, forge, inject and replay datagrams.
- **With `seed`** — AES-128-GCM with a key derived from the shared seed, a random 12-byte
  nonce transmitted in clear and not bound to the conversation/sequence. It hides content from
  casual inspection but allows replay and shares one long-lived key across every connection
  (96-bit birthday bound).

Neither mode authenticates peers or provides forward secrecy. This matches v2ray-core, which
documents `seed` as obfuscation, not a security feature.

**Decision (michongs.9):** do not redesign the cipher. Breaking the wire format would cut
interoperability with every existing mKCP peer for no protocol-level gain. Instead:

1. Treat mKCP as a transport for TLS/VLESS-encryption/REALITY, never as the security layer.
2. Keep this file and the option comments as the authoritative warning.
3. If confidentiality without an inner TLS is ever required, add a *new* transport/option
   with its own tag (and tests), leaving `v2raykcp` compatible.