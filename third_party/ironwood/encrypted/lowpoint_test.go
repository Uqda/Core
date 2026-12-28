package encrypted

import (
	"crypto/ed25519"
	"testing"

	"golang.org/x/crypto/nacl/box"
)

// lowOrderPoints are X25519 inputs whose shared secret is always zero.
var lowOrderPoints = map[string]boxPub{
	"zero": {},
	"one":  {1},
	"order 8 a": {0xe0, 0xeb, 0x7a, 0x7c, 0x3b, 0x41, 0xb8, 0xae, 0x16, 0x56, 0xe3, 0xfa, 0xf1, 0x9f, 0xc4, 0x6a,
		0xda, 0x09, 0x8d, 0xeb, 0x9c, 0x32, 0xb1, 0xfd, 0x86, 0x62, 0x05, 0x16, 0x5f, 0x49, 0xb8, 0x00},
	"order 8 b": {0x5f, 0x9c, 0x95, 0xbc, 0xa3, 0x50, 0x8c, 0x24, 0xb1, 0xd0, 0xb1, 0x55, 0x9c, 0x83, 0xef, 0x5b,
		0x04, 0x44, 0x5c, 0xc4, 0x58, 0x1c, 0x8e, 0x86, 0xd8, 0x22, 0x4e, 0xdd, 0xd0, 0x9f, 0x11, 0x57},
	"p-1": {0xec, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff,
		0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x7f},
}

func testIdentity(t *testing.T) (edPub, edPriv, *boxPriv) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	var ep edPub
	var es edPriv
	copy(ep[:], pub)
	copy(es[:], priv)
	return ep, es, es.toBox()
}

// A session init with an unusable ephemeral key is dropped.
func TestLowOrderEphemeralKeyIsRefused(t *testing.T) {
	from, _, _ := testIdentity(t)
	_, _, boxed := testIdentity(t)
	for name, point := range lowOrderPoints {
		data := make([]byte, sessionInitSize)
		data[0] = sessionTypeInit
		copy(data[1:], point[:])
		var init sessionInit
		if init.decrypt(boxed, &from, data, groupAuth{}) {
			t.Errorf("%s: accepted", name)
		}
		if point.usable() {
			t.Errorf("%s: reported usable", name)
		}
	}
}

// A correctly signed init must not install session keys that make the shared
// secret predictable.
func TestLowOrderSessionKeysAreRefused(t *testing.T) {
	from, fromPriv, _ := testIdentity(t)
	to, _, toBox := testIdentity(t)
	good, _ := newBoxKeys()
	for name, point := range lowOrderPoints {
		for _, keys := range [][2]boxPub{{point, good}, {good, point}} {
			init := newSessionInit(&keys[0], &keys[1], 0)
			data, err := init.encrypt(&fromPriv, &to, groupAuth{})
			if err != nil {
				t.Fatal(err)
			}
			var got sessionInit
			if got.decrypt(toBox, &from, data, groupAuth{}) {
				t.Errorf("%s: accepted", name)
			}
		}
	}
}

// getShared must stay byte-for-byte compatible with NaCl box.
func TestSharedKeyMatchesNaClBox(t *testing.T) {
	for range 32 {
		pub, _ := newBoxKeys()
		_, priv := newBoxKeys()
		var got boxShared
		if !getShared(&got, &pub, &priv) {
			t.Fatal("random key refused")
		}
		var want [32]byte
		box.Precompute(&want, (*[32]byte)(&pub), (*[32]byte)(&priv))
		if got != boxShared(want) {
			t.Fatal("shared key differs from box.Precompute")
		}
	}
}
