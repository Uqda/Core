// Package uqda embeds the license texts that must accompany every copy of
// Uqda, so each program can show them wherever it is installed.
package uqda

import _ "embed" // Required by go:embed.

var (
	//go:embed LICENSE
	license string
	//go:embed LICENSE.GPL-3.0
	gpl string
	//go:embed THIRD_PARTY_LICENSES.txt
	thirdParty string
)

// Licenses returns Uqda's own license, the GNU GPL it refers to, and the
// licenses of every component compiled into Uqda.
func Licenses() string {
	const line = "\n===============================================================================\n"
	return "UQDA CORE LICENSE (LGPL version 3 with a linking exception)\n\n" + license +
		line + "GNU GENERAL PUBLIC LICENSE, referred to by the license above" + line + "\n" + gpl +
		line + "\n" + thirdParty
}
