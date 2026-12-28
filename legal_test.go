package uqda

import (
	"strings"
	"testing"
)

func TestLicensesAreComplete(t *testing.T) {
	text := Licenses()
	for _, want := range []string{
		"GNU LESSER GENERAL PUBLIC LICENSE",
		"The precise terms and conditions for copying, distribution and",
		"Mozilla Public License Version 2.0",
		"github.com/Arceliar/ironwood: COPYRIGHT",
		"github.com/quic-go/quic-go: LICENSE",
		"Go standard library and golang.org/x/mobile: LICENSE",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("license texts lack %q", want)
		}
	}
}
