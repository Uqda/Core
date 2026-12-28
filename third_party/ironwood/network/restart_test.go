package network

import (
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/Arceliar/phony"
)

func rootOf(pc *PacketConn) (root publicKey, valid bool) {
	phony.Block(&pc.core.router, func() {
		root, _, valid = pc.core.router._getRootAndDists(pc.core.crypto.publicKey)
	})
	return
}

// A node that restarts with the same key hears its own old announcement from
// its peer. It must rejoin under the real root, not make itself root meanwhile.
func TestRestartedNodeDoesNotBecomeRootAgain(t *testing.T) {
	pubA, privA, _ := ed25519.GenerateKey(nil)
	pubB, privB, _ := ed25519.GenerateKey(nil)
	var a, b publicKey
	copy(a[:], pubA)
	copy(b[:], pubB)
	if !a.less(b) { // A has the better key, so it is the root.
		pubA, privA, pubB, privB = pubB, privB, pubA, privA
		a, b = b, a
	}
	root, _ := NewPacketConn(privA)
	defer root.Close()
	connect := func(leaf *PacketConn) func() {
		cA, cB := newDummyConn(pubA, pubB)
		go root.HandleConn(pubB, cA, 0)
		go leaf.HandleConn(pubA, cB, 0)
		return func() { cA.Close(); cB.Close() }
	}
	leaf, _ := NewPacketConn(privB)
	disconnect := connect(leaf)
	waitForRoot([]*PacketConn{root, leaf}, 30*time.Second)
	// Raise the sequence number the root remembers for the leaf.
	time.Sleep(3 * time.Second)
	for range 3 {
		phony.Block(&leaf.core.router, func() { leaf.core.router.refresh = true })
		time.Sleep(1100 * time.Millisecond)
	}
	disconnect()
	leaf.Close()

	leaf, _ = NewPacketConn(privB)
	defer leaf.Close()
	defer connect(leaf)()
	joined, lost := time.Time{}, time.Duration(0)
	start := time.Now()
	for time.Since(start) < 8*time.Second {
		time.Sleep(10 * time.Millisecond)
		got, valid := rootOf(leaf)
		switch {
		case valid && got == a && joined.IsZero():
			joined = time.Now()
		case !joined.IsZero() && (!valid || got != a):
			lost += 10 * time.Millisecond
		}
	}
	if joined.IsZero() {
		t.Fatal("the restarted node never rejoined")
	}
	t.Logf("rejoined after %s, then without the real root for %s", joined.Sub(start).Round(10*time.Millisecond), lost)
	if lost > 100*time.Millisecond {
		t.Errorf("the restarted node left the tree again for %s", lost)
	}
}
