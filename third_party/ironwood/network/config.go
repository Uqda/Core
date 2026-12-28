package network

import (
	"crypto/ed25519"
	"time"
)

const defaultMaxMessageSize = 1048576 // 1 megabyte

type config struct {
	routerRefresh      time.Duration
	routerTimeout      time.Duration
	peerKeepAliveDelay time.Duration
	peerTimeout        time.Duration
	peerMaxMessageSize uint64
	queueBurstSize     uint64
	queueMaxDelay      time.Duration
	bloomTransform     func(ed25519.PublicKey) ed25519.PublicKey
	pathNotify         func(ed25519.PublicKey)
	pathTimeout        time.Duration
	pathThrottle       time.Duration
}

type Option func(*config)

func configDefaults() Option {
	return func(c *config) {
		c.routerRefresh = 4 * time.Minute
		c.routerTimeout = 5 * time.Minute
		c.peerKeepAliveDelay = time.Second
		c.peerTimeout = 3 * time.Second
		c.peerMaxMessageSize = defaultMaxMessageSize
		c.bloomTransform = func(key ed25519.PublicKey) ed25519.PublicKey { return key }
		c.pathNotify = func(key ed25519.PublicKey) {}
		c.pathTimeout = time.Minute
		c.pathThrottle = time.Second
	}
}

func WithRouterRefresh(duration time.Duration) Option {
	return func(c *config) {
		c.routerRefresh = duration
	}
}

func WithRouterTimeout(duration time.Duration) Option {
	return func(c *config) {
		c.routerTimeout = duration
	}
}

func WithPeerKeepAliveDelay(duration time.Duration) Option {
	return func(c *config) {
		c.peerKeepAliveDelay = duration
	}
}

func WithPeerTimeout(duration time.Duration) Option {
	return func(c *config) {
		c.peerTimeout = duration
	}
}

func WithPeerMaxMessageSize(size uint64) Option {
	return func(c *config) {
		c.peerMaxMessageSize = size
	}
}

// WithQueueBurst lets a packet queue grow to size bytes while its oldest packet
// has waited less than maxDelay. Fast links then absorb bursts, and slow links
// still drop early instead of building up delay. Without it, queues hold at
// most the maximum message size.
func WithQueueBurst(size uint64, maxDelay time.Duration) Option {
	return func(c *config) {
		c.queueBurstSize = size
		c.queueMaxDelay = maxDelay
	}
}

func WithBloomTransform(xform func(key ed25519.PublicKey) ed25519.PublicKey) Option {
	return func(c *config) {
		c.bloomTransform = xform
	}
}

func WithPathNotify(notify func(key ed25519.PublicKey)) Option {
	return func(c *config) {
		c.pathNotify = notify
	}
}

func WithPathTimeout(duration time.Duration) Option {
	return func(c *config) {
		c.pathTimeout = duration
	}
}

func WithPathThrottle(duration time.Duration) Option {
	return func(c *config) {
		c.pathThrottle = duration
	}
}
