package core

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/url"
	"time"

	iwe "github.com/Arceliar/ironwood/encrypted"
	iwn "github.com/Arceliar/ironwood/network"
	iwt "github.com/Arceliar/ironwood/types"
	"github.com/Arceliar/phony"
	"github.com/gologme/log"

	"github.com/Uqda/Core/src/address"
	"github.com/Uqda/Core/src/identity"
	"github.com/Uqda/Core/src/version"
)

// Core represents one Uqda node.
type Core struct {
	phony.Inbox
	*iwe.PacketConn
	ctx    context.Context
	cancel context.CancelFunc
	secret ed25519.PrivateKey
	public ed25519.PublicKey
	links  links
	proto  protoHandler
	log    Logger
	config struct {
		tls                *tls.Config                // immutable after startup
		_listeners         map[ListenAddress]struct{} // configurable after startup
		peerFilter         func(ip net.IP) bool       // immutable after startup
		nodeinfo           NodeInfo                   // immutable after startup
		nodeinfoPrivacy    NodeInfoPrivacy            // immutable after startup
		_allowedPublicKeys map[[32]byte]struct{}      // configurable after startup
		groupPassword      string                     // immutable after startup
		requireFresh       bool                       // immutable after startup
	}
	pathNotify func(ed25519.PublicKey)
}

// New creates and starts a Core using cert as its persistent identity.
func New(cert *tls.Certificate, logger Logger, opts ...SetupOption) (*Core, error) {
	c := &Core{
		log: logger,
	}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	if c.log == nil {
		c.log = log.New(io.Discard, "", 0)
	}

	if name := version.BuildName(); name != "unknown" {
		c.log.Infoln("Build name:", name)
	}
	if version := version.BuildVersion(); version != "unknown" {
		c.log.Infoln("Build version:", version)
	}

	var err error
	c.config._listeners = map[ListenAddress]struct{}{}
	c.config._allowedPublicKeys = map[[32]byte]struct{}{}
	for _, opt := range opts {
		switch opt.(type) {
		case Peer, ListenAddress:
			// We can't do peers yet as the links aren't set up.
			continue
		default:
			if err = c._applyOption(opt); err != nil {
				return nil, fmt.Errorf("failed to apply configuration option %T: %w", opt, err)
			}
		}
	}
	if cert == nil || cert.PrivateKey == nil {
		return nil, fmt.Errorf("no private key supplied")
	}
	var ok bool
	if c.secret, ok = cert.PrivateKey.(ed25519.PrivateKey); !ok {
		return nil, fmt.Errorf("private key must be ed25519")
	}
	if len(c.secret) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("private key is incorrect length")
	}
	c.public = c.secret.Public().(ed25519.PublicKey)
	if address.AddrForKey(c.public) == nil {
		return nil, fmt.Errorf("public key cannot be represented as a Yggdrasil network address")
	}

	c.config.tls = identity.GenerateTLSConfig(cert)
	keyXform := func(key ed25519.PublicKey) ed25519.PublicKey {
		subnet := address.SubnetForKey(key)
		if subnet == nil {
			return nil
		}
		return subnet.GetKey()
	}
	if c.PacketConn, err = iwe.NewPacketConnWithPassword(
		c.secret,
		c.config.groupPassword,
		iwn.WithBloomTransform(keyXform),
		iwn.WithPeerMaxMessageSize(65535*2),
		iwn.WithPathNotify(c.doPathNotify),
		// With 64 KiB packets the default queue holds two, so an ordinary TCP
		// burst was dropped even on a fast link.
		iwn.WithQueueBurst(queueBurstSize, queueMaxDelay),
		// After a path breaks, look the destination up again quickly. The
		// 1s default left traffic stalled for about 2.7s after a relay went
		// away (measured by TestFailoverAroundLostRelay); lookups are still
		// limited per destination and only sent while the path is broken.
		iwn.WithPathThrottle(pathRetryThrottle),
	); err != nil {
		return nil, fmt.Errorf("error creating encryption: %w", err)
	}
	c.proto.init(c)
	if err := c.links.init(c); err != nil {
		return nil, fmt.Errorf("error initialising links: %w", err)
	}
	for _, opt := range opts {
		switch opt.(type) {
		case Peer, ListenAddress:
			// Now do the peers and listeners.
			if err = c._applyOption(opt); err != nil {
				return nil, fmt.Errorf("failed to apply configuration option %T: %w", opt, err)
			}
		default:
			continue
		}
	}
	if err := c.proto.nodeinfo.setNodeInfo(c.config.nodeinfo, bool(c.config.nodeinfoPrivacy)); err != nil {
		return nil, fmt.Errorf("error setting node info: %w", err)
	}
	for listenaddr := range c.config._listeners {
		u, err := url.Parse(string(listenaddr))
		if err != nil {
			// The URI, and an error about it, may contain a link password.
			c.log.Errorln("Ignoring a Listen entry that is not a valid URI; check it with -checkconf")
			continue
		}
		if _, err = c.links.listen(u, "", false); err != nil {
			// Network errors name the address. Never log the URI itself: it may
			// contain a link password.
			c.log.Errorln("Failed to start a listener:", err)
		}
	}
	return c, nil
}

// pathRetryThrottle is the shortest gap between two lookups for the same
// destination. A lookup is sent only while traffic to that destination
// meets a broken or unknown path.
const pathRetryThrottle = 250 * time.Millisecond

// A queue may hold a burst of queueBurstSize bytes as long as packets wait less
// than queueMaxDelay, which keeps slow links responsive.
const (
	queueBurstSize = 4 << 20
	queueMaxDelay  = 25 * time.Millisecond
)

// RetryPeersNow interrupts configured-peer backoff timers.
func (c *Core) RetryPeersNow() {
	phony.Block(&c.links, func() {
		for _, l := range c.links._links {
			select {
			case l.kick <- struct{}{}:
			default:
			}
		}
	})
}

// Stop shuts down the Uqda node.
func (c *Core) Stop() {
	phony.Block(c, func() {
		c.log.Infoln("Stopping...")
		_ = c._close()
		c.log.Infoln("Stopped")
	})
}

// _close mutates actor-owned state and must run on the Core inbox.
func (c *Core) _close() error {
	c.cancel()
	c.links.shutdown()
	err := c.Close()
	return err
}

// MTU returns the maximum session payload size.
func (c *Core) MTU() uint64 {
	const sessionTypeOverhead = 1
	MTU := min(c.PacketConn.MTU()-sessionTypeOverhead, 65535)
	return MTU
}

// ReadFrom reads one IPv6 packet and its remote node address.
func (c *Core) ReadFrom(p []byte) (n int, from net.Addr, err error) {
	buf := allocBytes(int(c.PacketConn.MTU()))
	defer freeBytes(buf)
	for {
		bs := buf
		n, from, err = c.PacketConn.ReadFrom(bs)
		if err != nil {
			return 0, from, err
		}
		if n == 0 {
			continue
		}
		switch bs[0] {
		case typeSessionTraffic:
		case typeSessionProto:
			var key keyArray
			copy(key[:], from.(iwt.Addr))
			data := append([]byte(nil), bs[1:n]...)
			c.proto.handleProto(nil, key, data)
			continue
		default:
			continue
		}
		bs = bs[1:n]
		copy(p, bs)
		n = min(len(p), len(bs))
		return
	}
}

// WriteTo writes one IPv6 packet to a remote node address.
func (c *Core) WriteTo(p []byte, addr net.Addr) (n int, err error) {
	buf := allocBytes(0)
	defer func() { freeBytes(buf) }()
	buf = append(buf, typeSessionTraffic)
	buf = append(buf, p...)
	n, err = c.PacketConn.WriteTo(buf, addr)
	if n > 0 {
		n--
	}
	return
}

func (c *Core) doPathNotify(key ed25519.PublicKey) {
	c.Act(nil, func() {
		if c.pathNotify != nil {
			c.pathNotify(key)
		}
	})
}

// SetPathNotify installs a callback for path changes.
func (c *Core) SetPathNotify(notify func(ed25519.PublicKey)) {
	c.Act(nil, func() {
		c.pathNotify = notify
	})
}

// Logger is the logging surface used by Core and its modules.
type Logger interface {
	Printf(string, ...any)
	Println(...any)
	Infof(string, ...any)
	Infoln(...any)
	Warnf(string, ...any)
	Warnln(...any)
	Errorf(string, ...any)
	Errorln(...any)
	Debugf(string, ...any)
	Debugln(...any)
	Traceln(...any)
}
