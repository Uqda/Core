// Package mobile exposes a gomobile-compatible Uqda API.
package mobile

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"runtime/debug"

	"github.com/gologme/log"

	uqda "github.com/Uqda/Core"
	"github.com/Uqda/Core/src/address"
	"github.com/Uqda/Core/src/config"
	"github.com/Uqda/Core/src/core"
	"github.com/Uqda/Core/src/firewall"
	"github.com/Uqda/Core/src/ipv6rwc"
	"github.com/Uqda/Core/src/multicast"
	"github.com/Uqda/Core/src/tun"
	"github.com/Uqda/Core/src/version"
)

// Uqda manages a node through types that gomobile can export. Apple clients
// handle TUN I/O natively and use the dummy TUN mode here.
type Uqda struct {
	core      *core.Core
	iprwc     *ipv6rwc.ReadWriteCloser
	config    *config.NodeConfig
	multicast *multicast.Multicast
	tun       *tun.TunAdapter // optional
	log       MobileLogger
	logger    *log.Logger
}

// StartAutoconfigure starts a node with a randomly generated configuration.
func (m *Uqda) StartAutoconfigure() error {
	return m.StartJSON([]byte("{}"))
}

// StartJSON starts a node with the supplied JSON configuration.
func (m *Uqda) StartJSON(configjson []byte) error {
	debug.SetMemoryLimit(1024 * 1024 * 40)

	logger := log.New(m.log, "", 0)
	logger.EnableLevel("error")
	logger.EnableLevel("warn")
	logger.EnableLevel("info")
	m.logger = logger
	m.config = config.GenerateConfig()
	if err := m.config.UnmarshalHJSON(configjson); err != nil {
		return fmt.Errorf("parse Uqda configuration: %w", err)
	}
	multicastOptions := []multicast.SetupOption{}
	for _, intf := range m.config.MulticastInterfaces {
		matcher, err := regexp.Compile(intf.Regex)
		if err != nil {
			return fmt.Errorf("invalid multicast interface regex %q: %w", intf.Regex, err)
		}
		if intf.Priority > 255 {
			return fmt.Errorf("multicast priority %d is outside the supported range 0-255", intf.Priority)
		}
		multicastOptions = append(multicastOptions, multicast.MulticastInterface{
			Regex:    matcher,
			Beacon:   intf.Beacon,
			Listen:   intf.Listen,
			Port:     intf.Port,
			Priority: uint8(intf.Priority),
			Password: intf.Password,
		})
	}
	// Set up the Uqda node itself.
	{
		iprange := net.IPNet{
			IP:   net.ParseIP("200::"),
			Mask: net.CIDRMask(7, 128),
		}
		options := []core.SetupOption{
			core.NodeInfo(m.config.NodeInfo),
			core.NodeInfoPrivacy(m.config.NodeInfoPrivacy),
			core.PeerFilter(func(ip net.IP) bool {
				return !iprange.Contains(ip)
			}),
		}
		if m.config.GroupPassword != "" {
			options = append(options, core.GroupPassword(m.config.GroupPassword))
		}
		if m.config.RequireFreshHandshake {
			options = append(options, core.RequireFreshHandshake(true))
		}
		for _, peer := range m.config.Peers {
			options = append(options, core.Peer{URI: peer})
		}
		if m.config.GroupPassword != "" {
			options = append(options, core.GroupPassword(m.config.GroupPassword))
		}
		for intf, peers := range m.config.InterfacePeers {
			for _, peer := range peers {
				options = append(options, core.Peer{URI: peer, SourceInterface: intf})
			}
		}
		for _, allowed := range m.config.AllowedPublicKeys {
			k, err := hex.DecodeString(allowed)
			if err != nil {
				return fmt.Errorf("invalid allowed public key %q: %w", allowed, err)
			}
			if len(k) != ed25519.PublicKeySize {
				return fmt.Errorf("invalid allowed public key %q: got %d bytes, want %d", allowed, len(k), ed25519.PublicKeySize)
			}
			options = append(options, core.AllowedPublicKey(k[:]))
		}
		for _, lAddr := range m.config.Listen {
			options = append(options, core.ListenAddress(lAddr))
		}
		var err error
		m.core, err = core.New(m.config.Certificate, logger, options...)
		if err != nil {
			return fmt.Errorf("start Uqda core: %w", err)
		}
		address, subnet := m.core.Address(), m.core.Subnet()
		logger.Infof("Your public key is %s", hex.EncodeToString(m.core.PublicKey()))
		logger.Infof("Your IPv6 address is %s", address.String())
		logger.Infof("Your IPv6 subnet is %s", subnet.String())
	}

	// Set up the multicast module.
	if len(m.config.MulticastInterfaces) > 0 {
		var err error
		logger.Infof("Initializing multicast %s", "")
		logger.Infof("Starting multicast %s", "")
		m.multicast, err = multicast.New(m.core, m.logger, multicastOptions...)
		if err != nil {
			m.core.Stop()
			m.core = nil
			return fmt.Errorf("start multicast discovery: %w", err)
		}
	}

	mtu := m.config.IfMTU
	m.iprwc = ipv6rwc.NewReadWriteCloser(m.core)
	fw, err := firewall.New(m.config.Firewall)
	if err != nil {
		m.core.Stop()
		m.core = nil
		return fmt.Errorf("start firewall: %w", err)
	}
	m.iprwc.SetFirewall(fw)
	if m.iprwc.MaxMTU() < mtu {
		mtu = m.iprwc.MaxMTU()
	}
	m.iprwc.SetMTU(mtu)
	return nil
}

// Send writes one complete IPv6 packet to Uqda.
func (m *Uqda) Send(p []byte) error {
	if m.iprwc == nil {
		return fmt.Errorf("Uqda is not started")
	}
	_, err := m.iprwc.Write(p)
	return err
}

// SendBuffer writes the first length bytes of p as one IPv6 packet.
func (m *Uqda) SendBuffer(p []byte, length int) error {
	if m.iprwc == nil {
		return fmt.Errorf("Uqda is not started")
	}
	if length < 0 || len(p) < length {
		return fmt.Errorf("invalid packet length %d for buffer of %d bytes", length, len(p))
	}
	_, err := m.iprwc.Write(p[:length])
	return err
}

// Recv waits for and returns one complete IPv6 packet from Uqda.
func (m *Uqda) Recv() ([]byte, error) {
	if m.iprwc == nil {
		return nil, fmt.Errorf("Uqda is not started")
	}
	var buf [65535]byte
	n, err := m.iprwc.Read(buf[:])
	return buf[:n], err
}

// RecvBuffer waits for one IPv6 packet, writes it into buf and returns its size.
func (m *Uqda) RecvBuffer(buf []byte) (int, error) {
	if m.iprwc == nil {
		return 0, fmt.Errorf("Uqda is not started")
	}
	return m.iprwc.Read(buf)
}

// Licenses returns the license texts an app that embeds Uqda must show or
// include, for Uqda and everything compiled into it.
func Licenses() string {
	return uqda.Licenses()
}

// TakeOverTUN hands an open TUN file descriptor to the node.
func (m *Uqda) TakeOverTUN(fd int32) error {
	if m.iprwc == nil {
		return fmt.Errorf("Uqda is not started")
	}
	options := []tun.SetupOption{
		tun.FileDescriptor(fd),
		tun.InterfaceMTU(m.iprwc.MTU()),
	}
	var err error
	m.tun, err = tun.New(m.iprwc, m.logger, options...)
	return err
}

// PeersCallback receives the number of established peer connections.
type PeersCallback interface {
	OnPeersChanged(count int)
}

// SetPeersCallback reports the current count and later changes. Register it
// after startup; nil unregisters it.
func (m *Uqda) SetPeersCallback(cb PeersCallback) {
	if m.core == nil {
		return
	}
	if cb == nil {
		m.core.SetPeersCallback(nil)
		return
	}
	m.core.SetPeersCallback(cb.OnPeersChanged)
}

// Stop shuts down the mobile Uqda instance.
func (m *Uqda) Stop() error {
	m.SetPeersCallback(nil)
	logger := log.New(m.log, "", 0)
	logger.EnableLevel("info")
	logger.Infof("Stopping the mobile Uqda instance %s", "")
	if m.multicast != nil {
		logger.Infof("Stopping multicast %s", "")
		if err := m.multicast.Stop(); err != nil {
			return err
		}
	}
	logger.Infof("Stopping TUN device %s", "")
	if m.tun != nil {
		if err := m.tun.Stop(); err != nil {
			return err
		}
	}
	logger.Infof("Stopping Uqda core %s", "")
	if m.core != nil {
		m.core.Stop()
	}
	return nil
}

// RetryPeersNow resets peer backoff timers and dials immediately.
func (m *Uqda) RetryPeersNow() {
	m.core.RetryPeersNow()
}

// GenerateConfigJSON returns a mobile-friendly JSON configuration.
func GenerateConfigJSON() []byte {
	nc := config.GenerateConfig()
	nc.IfName = "none"
	if json, err := json.Marshal(nc); err == nil {
		return json
	}
	return nil
}

// GetAddressString returns the node's IPv6 address.
func (m *Uqda) GetAddressString() string {
	ip := m.core.Address()
	return ip.String()
}

// GetSubnetString returns the node's IPv6 subnet in CIDR notation.
func (m *Uqda) GetSubnetString() string {
	subnet := m.core.Subnet()
	return subnet.String()
}

// GetPublicKeyString returns the node's hexadecimal public key.
func (m *Uqda) GetPublicKeyString() string {
	return hex.EncodeToString(m.core.GetSelf().Key)
}

// GetRoutingEntries returns the routing-table entry count.
func (m *Uqda) GetRoutingEntries() int {
	return int(m.core.GetSelf().RoutingEntries)
}

// GetPeersJSON returns current peer state as JSON.
func (m *Uqda) GetPeersJSON() (result string) {
	peers := []struct {
		core.PeerInfo
		IP string
	}{}
	for _, v := range m.core.GetPeers() {
		var ip string
		if a := address.AddrForKey(v.Key); a != nil {
			ip = net.IP(a[:]).String()
		}
		peers = append(peers, struct {
			core.PeerInfo
			IP string
		}{
			PeerInfo: v,
			IP:       ip,
		})
	}
	if res, err := json.Marshal(peers); err == nil {
		return string(res)
	}
	return "{}"
}

// GetPathsJSON returns current path state as JSON.
func (m *Uqda) GetPathsJSON() (result string) {
	if res, err := json.Marshal(m.core.GetPaths()); err == nil {
		return string(res)
	}
	return "{}"
}

// GetTreeJSON returns the current routing tree as JSON.
func (m *Uqda) GetTreeJSON() (result string) {
	if res, err := json.Marshal(m.core.GetTree()); err == nil {
		return string(res)
	}
	return "{}"
}

// GetMTU returns the configured node MTU. This must be called AFTER Start.
func (m *Uqda) GetMTU() int {
	return int(m.core.MTU())
}

// GetVersion returns the machine-readable Uqda release version.
func GetVersion() string {
	return version.BuildVersion()
}

// ConfigSummary contains identity information derived from a configuration.
type ConfigSummary struct {
	PublicKey   string
	IPv6Address string
	IPv6Subnet  string
}

// SummaryForConfig validates a configuration and returns its public identity.
func SummaryForConfig(b []byte) *ConfigSummary {
	cfg := config.GenerateConfig()
	if err := cfg.UnmarshalHJSON(b); err != nil {
		return nil
	}
	if len(cfg.PrivateKey) != ed25519.PrivateKeySize {
		return nil
	}
	pub := ed25519.PrivateKey(cfg.PrivateKey).Public().(ed25519.PublicKey)
	hpub := hex.EncodeToString(pub)
	addrPtr, snetPtr := address.AddrForKey(pub), address.SubnetForKey(pub)
	if addrPtr == nil || snetPtr == nil {
		return nil
	}
	addr := net.IP(addrPtr[:])
	snet := net.IPNet{
		IP:   append(snetPtr[:], 0, 0, 0, 0, 0, 0, 0, 0),
		Mask: net.CIDRMask(64, 128),
	}
	return &ConfigSummary{
		PublicKey:   hpub,
		IPv6Address: addr.String(),
		IPv6Subnet:  snet.String(),
	}
}
