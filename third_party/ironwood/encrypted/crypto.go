package encrypted

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/nacl/box"
	"golang.org/x/crypto/salsa20/salsa"

	"github.com/Arceliar/ironwood/encrypted/internal/e2c"
	"github.com/Arceliar/ironwood/types"
)

/********
 * util *
 ********/

func bytesEqual(a, b []byte) bool {
	return bytes.Equal(a, b)
}

func bytesPush(dest, source []byte, offset int) (newOffset int) {
	copy(dest[offset:], source)
	return offset + len(source)
}

func bytesPop(dest, source []byte, offset int) (newOffset int) {
	copy(dest[:], source[offset:])
	return offset + len(dest)
}

/******
 * ed *
 ******/

const (
	edPubSize  = 32
	edPrivSize = 64
	edSigSize  = 64
)

type edPub [edPubSize]byte
type edPriv [edPrivSize]byte
type edSig [edSigSize]byte

func edSign(msg []byte, priv *edPriv, preimage []byte) *edSig {
	var sig edSig
	if len(preimage) > 0 {
		copy(sig[:], ed25519.Sign(priv[:], append(preimage, msg...)))
	} else {
		copy(sig[:], ed25519.Sign(priv[:], msg))
	}
	return &sig
}

func edCheck(msg []byte, sig *edSig, pub *edPub, preimage []byte) bool {
	// edCheck is only called when decrypting session inits, so no real
	// performance penalty from doing this each time.
	if !types.IsPublicKeyValid(*pub) {
		return false
	}
	if len(preimage) > 0 {
		return ed25519.Verify(pub[:], append(preimage, msg...), sig[:])
	} else {
		return ed25519.Verify(pub[:], msg, sig[:])
	}
}

func (pub *edPub) asKey() ed25519.PublicKey {
	return ed25519.PublicKey(pub[:])
}

func (pub *edPub) toBox() (*boxPub, error) {
	var c boxPub
	e := e2c.Ed25519PublicKeyToCurve25519(pub.asKey())
	copy(c[:], e)
	return &c, nil
}

func (priv *edPriv) toBox() *boxPriv {
	var c boxPriv
	e := e2c.Ed25519PrivateKeyToCurve25519(ed25519.PrivateKey(priv[:]))
	copy(c[:], e)
	return &c
}

func (priv *edPriv) pub() *edPub {
	pk := ed25519.PrivateKey(priv[:]).Public().(ed25519.PublicKey)
	pub := new(edPub)
	copy(pub[:], pk[:])
	return pub
}

/*******
 * box *
 *******/

const (
	boxPubSize    = 32
	boxPrivSize   = 32
	boxSharedSize = 32
	boxNonceSize  = 24
	boxOverhead   = box.Overhead
)

type boxPub [boxPubSize]byte
type boxPriv [boxPrivSize]byte
type boxShared [boxSharedSize]byte
type boxNonce [boxNonceSize]byte

func newBoxKeys() (pub boxPub, priv boxPriv) {
	bpub, bpriv, err := box.GenerateKey(rand.Reader)
	if err != nil {
		panic("failed to generate keys")
	}
	pub, priv = boxPub(*bpub), boxPriv(*bpriv)
	return
}

// getShared computes the shared key with a peer's public key. It reports false
// when the key is unusable (a low-order point gives a predictable secret), so
// callers can drop the message that carried it.
func getShared(out *boxShared, pub *boxPub, priv *boxPriv) bool {
	secret, err := curve25519.X25519(priv[:], pub[:])
	if err != nil {
		*out = boxShared{}
		return false
	}
	var point [32]byte
	copy(point[:], secret)
	clear(secret)
	// The same derivation as box.Precompute: HSalsa20 with a zero nonce.
	salsa.HSalsa20((*[32]byte)(out), new([16]byte), &point, &salsa.Sigma)
	clear(point[:])
	return true
}

// usable reports whether pub can take part in a key agreement. Session keys
// are checked when they arrive, so getShared cannot fail for them later.
func (pub *boxPub) usable() bool {
	var shared boxShared
	priv := boxPriv{1}
	return getShared(&shared, pub, &priv)
}

func boxOpen(out, boxed []byte, nonce uint64, shared *boxShared) ([]byte, bool) {
	n := nonceForUint64(nonce)
	return box.OpenAfterPrecomputation(out, boxed, (*[24]byte)(&n), (*[32]byte)(shared))
}

func boxSeal(out, msg []byte, nonce uint64, shared *boxShared) []byte {
	n := nonceForUint64(nonce)
	return box.SealAfterPrecomputation(out, msg, (*[24]byte)(&n), (*[32]byte)(shared))
}

// TODO we need to catch if nonce hits its max value and force a rekey
//  To that end, maybe we can use a smaller nonce size? or a vuint and reset on uint64 max?

func nonceForUint64(u64 uint64) boxNonce {
	var nonce boxNonce
	slice := nonce[boxNonceSize-8:]
	binary.BigEndian.PutUint64(slice, u64)
	return nonce
}

/*********
 * group *
 *********/

type groupAuth struct {
	enabled bool
	secret  [32]byte
}

// These parameters and the domain salt are part of Uqda's private-group
// authentication protocol. Changing them requires upgrading every group member.
// The salt is deliberately shared, not a per-node password-storage salt: nodes
// with the same password must derive the same signature preimage without a
// negotiation that could downgrade authentication. Use a random group password;
// a shared salt does not prevent precomputation across groups using weak passwords.
const groupAuthSalt = "uqda/group-auth/argon2id/v1"

func newGroupAuth(password string) groupAuth {
	if password == "" {
		return groupAuth{}
	}
	// RFC 9106's memory-constrained Argon2id profile: 64 MiB, three passes,
	// four lanes, and a 256-bit result. Derive once at PacketConn creation,
	// never in response to incoming packets. There is no legacy SHA-256 fallback.
	key := argon2.IDKey([]byte(password), []byte(groupAuthSalt), 3, 64*1024, 4, 32)
	auth := groupAuth{enabled: true}
	copy(auth.secret[:], key)
	clear(key)
	return auth
}

func (auth groupAuth) preimage() []byte {
	if auth.enabled {
		return auth.secret[:]
	}
	return nil
}
