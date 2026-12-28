# Third-party licenses

Uqda Core's own code is licensed under LGPLv3 with a linking exception
([LICENSE](LICENSE)). The release binaries also contain the components below,
each under its own license. **The full license texts are in
[THIRD_PARTY_LICENSES.txt](THIRD_PARTY_LICENSES.txt)** and inside the program:
run `uqda licenses`. Versions are pinned in [go.mod](go.mod).

CI checks both files on every change: a new dependency fails the build until it
is listed here with a license from the allowed set (MIT, BSD-2-Clause,
BSD-3-Clause, ISC, Apache-2.0, MPL-2.0, Zlib; `contrib/licenses/check.sh`) and
its text is included (`go run ./contrib/licenses`).

## Go modules compiled into the binaries

| Module | License | Notes |
|---|---|---|
| `github.com/Arceliar/ironwood` | MPL-2.0 | Vendored in [third_party/ironwood](third_party/ironwood) with a local fix; source of modified files available there ([UQDA-PATCHES](third_party/ironwood/UQDA-PATCHES.md)) |
| `github.com/Arceliar/ironwood/encrypted/internal/e2c` | BSD-3-Clause | Ed25519-to-Curve25519 conversion inside Ironwood, under its own license |
| `github.com/Arceliar/phony` | MPL-2.0 | Unmodified |
| `github.com/bits-and-blooms/bitset` | BSD-3-Clause | |
| `github.com/bits-and-blooms/bloom/v3` | BSD-2-Clause | |
| `github.com/cespare/xxhash/v2` | MIT | |
| `github.com/clipperhouse/displaywidth` | MIT | |
| `github.com/clipperhouse/uax29/v2` | MIT | |
| `github.com/coder/websocket` | ISC | |
| `filippo.io/edwards25519` | BSD-3-Clause | Public key validation |
| `github.com/fatih/color` | MIT | |
| `github.com/goccy/go-json` | MIT | |
| `github.com/gologme/log` | BSD-3-Clause | |
| `github.com/hashicorp/go-syslog` | MIT | |
| `github.com/hjson/hjson-go/v4` | MIT | |
| `github.com/kardianos/minwinsvc` | Zlib | Windows only |
| `github.com/mattn/go-colorable` | MIT | |
| `github.com/mattn/go-isatty` | MIT | |
| `github.com/mattn/go-runewidth` | MIT | |
| `github.com/olekukonko/cat` | MIT | |
| `github.com/olekukonko/errors` | MIT | |
| `github.com/olekukonko/ll` | MIT | |
| `github.com/olekukonko/tablewriter` | MIT | |
| `github.com/quic-go/quic-go` | MIT | |
| `github.com/vishvananda/netlink` | Apache-2.0 | Linux only |
| `github.com/vishvananda/netns` | Apache-2.0 | Linux only |
| `github.com/wlynxg/anet` | BSD-3-Clause | Interface addresses for multicast discovery |
| `golang.org/x/crypto` | BSD-3-Clause | |
| `golang.org/x/net` | BSD-3-Clause | |
| `golang.org/x/sys` | BSD-3-Clause | |
| `golang.org/x/text` | BSD-3-Clause | |
| `golang.zx2c4.com/wintun` | MIT | Go bindings only; the driver DLL is listed below |
| `golang.zx2c4.com/wireguard` | MIT | TUN support |
| `golang.zx2c4.com/wireguard/windows` | MIT | Windows only |
| `rsc.io/qr` | BSD-3-Clause | |
| `suah.dev/protect` | ISC | OpenBSD pledge/unveil |
| Go standard library and `golang.org/x/mobile` | BSD-3-Clause | |

## Files shipped next to the binaries

| File | Where | License |
|---|---|---|
| `wintun.dll` 0.14.1 | Windows MSI | WireGuard LLC *Prebuilt Binaries License*, shipped unmodified as `wintun-LICENSE.txt` beside it. It may be redistributed only together with software that uses it through its published API, as Uqda does, and must not be modified. Wintun and WireGuard are trademarks of their owners, used here only to name the component. |

`contrib/uqda-brute-simple` is a separate tool with its own license and is not
part of the release binaries.

## Obligations this list covers

- **MPL-2.0 (Ironwood, Phony):** source of these components, including Uqda's
  changes to Ironwood, is available in this repository under MPL-2.0.
- **Apache-2.0 (netlink, netns):** neither project ships a NOTICE file; their
  license texts apply.
- **BSD, MIT, ISC, Zlib:** copyright notices and license texts are reproduced in
  full in THIRD_PARTY_LICENSES.txt and by `uqda licenses`.
- **LGPL-3.0 (Uqda Core):** [LICENSE](LICENSE) and the GNU GPL it refers to
  ([LICENSE.GPL-3.0](LICENSE.GPL-3.0)) come with every package.

This inventory is maintained in good faith and is not legal advice. Where it
and a component's own license differ, the component's license applies.
