# Uqda's pinned Ironwood snapshot

Base: `github.com/Arceliar/ironwood`
commit `92de31e0fe098c4f99f5569795200e9850d55c64`
module `v0.0.0-20261220114315-92de31e0fe09`.

The upstream sources, COPYRIGHT and MPL-2.0 LICENSE are preserved. This is a local
replacement for that exact snapshot, not a new upstream release or endorsement.

Local changes:

- `network/debug.go`: snapshot registry membership first, then read mutable
  signature timing on each peer's actor. Previously the registry actor read
  `srst`/`srrt` while the peer actor could write them. Do not nest blocking actor
  calls: registry callbacks may otherwise deadlock with connection shutdown.
- `network/debug_test.go`: concurrent timestamp writes and peer snapshot reads,
  plus snapshot reads while peers are removed and added. Run with the race detector.
- `encrypted/crypto.go`: Uqda private groups derive their signature preimage with
  Argon2id (64 MiB, three passes, four lanes, 32-byte output) once at startup.
  The fixed `uqda/group-auth/argon2id/v1` salt is a protocol domain separator,
  not a unique password-storage salt. Keep group passwords strong and random.
- `encrypted/crypto_test.go`: pinned KDF vector, unchanged empty/public mode,
  same/different/absent password handshakes, and rejection of legacy signatures.
- `encrypted/crypto.go`, `encrypted/session.go`: key agreement reports
  unusable X25519 keys as an error, and session messages carrying them are
  dropped. The derived key is unchanged for every valid key.
- `encrypted/lowpoint_test.go`: refusal of low-order keys and byte-for-byte
  agreement with NaCl box.
- `network/config.go`, `packetqueue.go`, `peers.go`, `packetconn.go`: optional
  `WithQueueBurst`. Queues may grow beyond the message size limit while packets
  are not waiting long. `packetqueue_test.go` covers it.
- `network/router.go`: a node that learns of its own newer announcement after a
  restart asks its peers for new responses at once, so it no longer makes itself
  root for about a second. Found and described by @junkerderprovinz in
  yggdrasil-network/yggdrasil-go#1422. `restart_test.go` covers it.
- `encrypted/session.go`: the session timer, touched by every packet, is reused
  instead of recreated (yggdrasil-network/yggdrasil-go#1421).

No packet formats, routing decisions or public-mode wire versions are changed.
Private-group authentication IS changed: every group member must upgrade together
from 26.0.1 or earlier. No legacy fallback is offered. The independent pinned-upstream
public interoperability gate remains mandatory. Remove the local replacement only
when upstream contains equivalent verified fixes AND a deliberate migration plan
preserves Uqda private-group authentication. The root module retains the original
version and checksum as provenance.

Go consumers do not inherit dependency-module `replace` directives. This local
patch is included by builds using Core as the main module, including all release
packages. A downstream Go main module must opt into the replacement explicitly;
otherwise it selects the original upstream module version.
