package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"

	"suah.dev/protect"

	"github.com/gologme/log"
	"github.com/hjson/hjson-go/v4"
	"github.com/kardianos/minwinsvc"

	"github.com/Uqda/Core/internal/autopeer"
	"github.com/Uqda/Core/internal/netwatch"
	"github.com/Uqda/Core/src/address"
	"github.com/Uqda/Core/src/admin"
	"github.com/Uqda/Core/src/config"
	"github.com/Uqda/Core/src/firewall"
	"github.com/Uqda/Core/src/invite"
	"github.com/Uqda/Core/src/ipv6rwc"

	"github.com/Uqda/Core/internal/cli"
	"github.com/Uqda/Core/src/core"
	"github.com/Uqda/Core/src/multicast"
	"github.com/Uqda/Core/src/tun"
	"github.com/Uqda/Core/src/version"
)

type node struct {
	core      *core.Core
	tun       *tun.TunAdapter
	multicast *multicast.Multicast
	admin     *admin.AdminSocket
	autoPeers context.CancelFunc
	netWatch  context.CancelFunc
	invites   *invite.Manager
}

func (n *node) stop() {
	if n.netWatch != nil {
		n.netWatch()
	}
	if n.autoPeers != nil {
		n.autoPeers()
	}
	if n.invites != nil {
		n.invites.Stop()
	}
	if n.admin != nil {
		_ = n.admin.Stop()
	}
	if n.multicast != nil {
		_ = n.multicast.Stop()
	}
	if n.tun != nil {
		_ = n.tun.Stop()
	}
	if n.core != nil {
		n.core.Stop()
	}
}

func main() {
	os.Exit(run())
}

func run() int {
	genconf := flag.Bool("genconf", false, "print a new config to stdout")
	useconf := flag.Bool("useconf", false, "read HJSON/JSON config from stdin")
	useconffile := flag.String("useconffile", "", "read HJSON/JSON config from specified file path")
	normaliseconf := flag.Bool("normaliseconf", false, "use in combination with either -useconf or -useconffile, outputs your configuration normalised")
	exportkey := flag.Bool("exportkey", false, "use in combination with either -useconf or -useconffile, outputs your private key in PEM format")
	confjson := flag.Bool("json", false, "print configuration from -genconf or -normaliseconf as JSON instead of HJSON")
	autoconf := flag.Bool("autoconf", false, "automatic mode (dynamic IP, peer with IPv6 neighbors)")
	ver := flag.Bool("version", false, "prints the version of this build")
	logto := flag.String("logto", "stdout", "file path to log to, \"syslog\" or \"stdout\"")
	getaddr := flag.Bool("address", false, "use in combination with either -useconf or -useconffile, outputs your IPv6 address")
	getsnet := flag.Bool("subnet", false, "use in combination with either -useconf or -useconffile, outputs your IPv6 subnet")
	getpkey := flag.Bool("publickey", false, "use in combination with either -useconf or -useconffile, outputs your public key")
	checkconf := flag.Bool("checkconf", false, "use in combination with either -useconf or -useconffile, validates the configuration and exits without starting the node")
	loglevel := flag.String("loglevel", "info", "loglevel to enable")
	chuserto := flag.String("user", "", "user (and, optionally, group) to set UID/GID to")
	notifyFd := flag.Int("notifyfd", -1, "write a newline to this file-descriptor to indicate readiness to a service manager")
	flag.Usage = func() {
		cli.Help(flag.CommandLine.Output(), "uqda", version.DisplayName())
		fmt.Fprintln(flag.CommandLine.Output(), "  Daemon: uqda -useconffile PATH\n\n  Daemon options:")
		flag.PrintDefaults()
	}
	if code, handled := dispatchCLI(os.Args[1:], flag.Usage); handled {
		return code
	}
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "Uqda: unexpected arguments; run 'uqda help'.")
		return 2
	}

	done := make(chan struct{})
	defer close(done)

	// Catch interrupts from the operating system to exit gracefully.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)

	// Create a new logger that logs output to stdout.
	var logger *log.Logger
	switch *logto {
	case "stdout":
		logger = log.New(os.Stdout, "", log.Flags())

	case "syslog":
		logger = newSystemLogger()

	default:
		if logfd, err := os.OpenFile(*logto, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
			logger = log.New(logfd, "", log.Flags())
		}
	}
	if logger == nil {
		logger = log.New(os.Stdout, "", log.Flags())
		logger.Warnln("Logging defaulting to stdout")
	}
	if *normaliseconf {
		setLogLevel("error", logger)
	} else {
		setLogLevel(*loglevel, logger)
	}

	cfg := config.GenerateConfig()
	var err error
	switch {
	case *ver:
		fmt.Println(version.DisplayName())
		return 0

	case *autoconf:
		// Generate an ephemeral identity and select ports and TUN defaults.

	case *useconf:
		if _, err := cfg.ReadFrom(os.Stdin); err != nil {
			logger.Errorln("Unable to read configuration from standard input:", err)
			return 1
		}

	case *useconffile != "":
		warnIfConfigFilePermissionsAreUnsafe(*useconffile, logger)
		f, err := os.Open(*useconffile)
		if err != nil {
			logger.Errorln("Unable to open configuration file:", err)
			return 1
		}
		if _, err := cfg.ReadFrom(f); err != nil {
			_ = f.Close()
			logger.Errorln("Unable to read configuration file:", err)
			return 1
		}
		if err := f.Close(); err != nil {
			logger.Errorln("Unable to close configuration file:", err)
			return 1
		}

	case *genconf:
		cfg.AdminListen = ""
		// New nodes start with the inbound firewall on. Existing
		// configurations without a Firewall section keep it off.
		cfg.Firewall = config.DefaultFirewall()
		var bs []byte
		if *confjson {
			bs, err = json.MarshalIndent(cfg, "", "  ")
		} else {
			bs, err = hjson.Marshal(cfg)
		}
		if err != nil {
			logger.Errorln("Unable to encode generated configuration:", err)
			return 1
		}
		fmt.Println(string(bs))
		return 0

	default:
		if *getaddr || *getsnet || *getpkey || *checkconf || *normaliseconf || *exportkey {
			fmt.Fprintln(os.Stderr, "Uqda: this operation requires -useconf or -useconffile PATH.")
			return 2
		}
		flag.Usage()
		return 0
	}

	if problems := validateConfig(cfg); len(problems) > 0 {
		fmt.Fprintln(os.Stderr, "Configuration is invalid:")
		for _, problem := range problems {
			fmt.Fprintln(os.Stderr, " -", problem)
		}
		return 1
	}

	if cfg.PrivateKeyPath != "" {
		warnIfConfigFilePermissionsAreUnsafe(cfg.PrivateKeyPath, logger)
	}

	privateKey := ed25519.PrivateKey(cfg.PrivateKey)
	publicKey := privateKey.Public().(ed25519.PublicKey)

	switch {
	case *getaddr:
		addr := address.AddrForKey(publicKey)
		ip := net.IP(addr[:])
		fmt.Println(ip.String())
		return 0

	case *getsnet:
		snet := address.SubnetForKey(publicKey)
		ipnet := net.IPNet{
			IP:   append(snet[:], 0, 0, 0, 0, 0, 0, 0, 0),
			Mask: net.CIDRMask(len(snet)*8, 128),
		}
		fmt.Println(ipnet.String())
		return 0

	case *getpkey:
		fmt.Println(hex.EncodeToString(publicKey))
		return 0

	case *checkconf:
		fmt.Println("Configuration is valid.")
		return 0

	case *normaliseconf:
		cfg.AdminListen = ""
		if cfg.PrivateKeyPath != "" {
			cfg.PrivateKey = nil
		}
		var bs []byte
		if *confjson {
			bs, err = json.MarshalIndent(cfg, "", "  ")
		} else {
			bs, err = hjson.Marshal(cfg)
		}
		if err != nil {
			logger.Errorln("Unable to encode normalized configuration:", err)
			return 1
		}
		fmt.Println(string(bs))
		return 0

	case *exportkey:
		pem, err := cfg.MarshalPEMPrivateKey()
		if err != nil {
			logger.Errorln("Unable to export the private key:", err)
			return 1
		}
		fmt.Println(string(pem))
		return 0
	}

	n := &node{}

	logger.Infoln("Starting Uqda Core")

	// Set up the Uqda node itself.
	{
		iprange := net.IPNet{
			IP:   net.ParseIP("200::"),
			Mask: net.CIDRMask(7, 128),
		}
		options := []core.SetupOption{
			core.NodeInfo(cfg.NodeInfo),
			core.NodeInfoPrivacy(cfg.NodeInfoPrivacy),
			core.PeerFilter(func(ip net.IP) bool {
				return !iprange.Contains(ip)
			}),
		}
		for _, addr := range cfg.Listen {
			options = append(options, core.ListenAddress(addr))
		}
		for _, peer := range cfg.Peers {
			options = append(options, core.Peer{URI: peer})
		}
		if cfg.GroupPassword != "" {
			options = append(options, core.GroupPassword(cfg.GroupPassword))
		}
		if cfg.RequireFreshHandshake {
			options = append(options, core.RequireFreshHandshake(true))
		}
		for intf, peers := range cfg.InterfacePeers {
			for _, peer := range peers {
				options = append(options, core.Peer{URI: peer, SourceInterface: intf})
			}
		}
		for _, allowed := range cfg.AllowedPublicKeys {
			k, err := hex.DecodeString(allowed)
			if err != nil {
				logger.Errorln("Invalid allowed public key:", err)
				return 1
			}
			options = append(options, core.AllowedPublicKey(k[:]))
		}
		if n.core, err = core.New(cfg.Certificate, logger, options...); err != nil {
			logger.Errorln("Unable to start Uqda core:", err)
			return 1
		}
		address, subnet := n.core.Address(), n.core.Subnet()
		logger.Printf("Your public key is %s", hex.EncodeToString(n.core.PublicKey()))
		logger.Printf("Your IPv6 address is %s", address.String())
		logger.Printf("Your IPv6 subnet is %s", subnet.String())
	}

	// Set up the admin socket.
	{
		options := []admin.SetupOption{
			admin.ListenAddress(cfg.AdminListen),
		}
		if cfg.LogLookups {
			options = append(options, admin.LogLookups{})
		}
		if n.admin, err = admin.New(n.core, logger, options...); err != nil {
			n.stop()
			logger.Errorln("Unable to start the admin listener:", err)
			return 1
		}
		if n.admin != nil {
			n.admin.SetupAdminHandlers()
		}
	}

	// Set up the multicast module.
	{
		options := []multicast.SetupOption{}
		for _, intf := range cfg.MulticastInterfaces {
			matcher, err := regexp.Compile(intf.Regex)
			if err != nil {
				logger.Errorln("Invalid multicast interface regex:", err)
				n.stop()
				return 1
			}
			options = append(options, multicast.MulticastInterface{
				Regex:    matcher,
				Beacon:   intf.Beacon,
				Listen:   intf.Listen,
				Port:     intf.Port,
				Priority: uint8(intf.Priority), // #nosec G115 -- validateConfig rejects values above 255.
				Password: intf.Password,
			})
		}
		if n.multicast, err = multicast.New(n.core, logger, options...); err != nil {
			n.stop()
			logger.Errorln("Unable to start multicast discovery:", err)
			return 1
		}
		if n.admin != nil && n.multicast != nil {
			n.multicast.SetupAdminHandlers(n.admin)
		}
	}

	// Keep healthy public peers, if enabled.
	{
		apCfg, err := autoPeersConfig(cfg.AutoPeers)
		if err != nil {
			n.stop()
			logger.Errorln("Unable to start automatic peers:", err)
			return 1
		}
		var manager *autopeer.Manager
		if cfg.AutoPeers.Enabled {
			manager, n.autoPeers = startAutoPeers(apCfg, n.core, logger)
		}
		if n.admin != nil {
			autopeer.SetupAdminHandlers(n.admin, manager)
		}

		// Redial peers at once when the host's network changes, instead of
		// waiting out a reconnect backoff that can reach an hour.
		watchCtx, stopWatch := context.WithCancel(context.Background())
		n.netWatch = stopWatch
		go netwatch.New(func() {
			logger.Infof("Network change detected: reconnecting peers now")
			n.core.RetryPeersNow()
			manager.Kick()
		}).Run(watchCtx)
	}

	// Set up the TUN module.
	{
		options := []tun.SetupOption{
			tun.InterfaceName(cfg.IfName),
			tun.InterfaceMTU(cfg.IfMTU),
		}
		rwc := ipv6rwc.NewReadWriteCloser(n.core)
		fw, err := firewall.New(cfg.Firewall)
		if err != nil {
			n.stop()
			logger.Errorln("Unable to start the firewall:", err)
			return 1
		}
		rwc.SetFirewall(fw)
		if fw == nil {
			logger.Warnln("Inbound firewall is disabled: any node that can reach this address can reach its services. Set Firewall.Enabled in the configuration to restrict access.")
		} else {
			logger.Infof("Inbound firewall enabled with %d rule(s); ping %s", len(cfg.Firewall.Rules), map[bool]string{true: "allowed", false: "blocked"}[cfg.Firewall.AllowPing])
		}
		if fw != nil {
			for _, warning := range firewall.Warnings(cfg.Firewall) {
				logger.Warnln(warning)
			}
		}
		if n.admin != nil {
			firewall.SetupAdminHandlers(n.admin, rwc.Firewall)
		}
		if n.admin != nil {
			n.invites = invite.New(cfg.Certificate, publicKey, cfg.InvitePort, inviteGrant(cfg, publicKey), logger)
			invite.SetupAdminHandlers(n.admin, n.invites)
		}
		if n.tun, err = tun.New(rwc, logger, options...); err != nil {
			n.stop()
			logger.Errorln("Unable to start the TUN interface:", err)
			return 1
		}
		if n.admin != nil && n.tun != nil {
			n.tun.SetupAdminHandlers(n.admin)
		}
	}

	// Windows services invoke this callback during shutdown.
	minwinsvc.SetOnExit(func() {
		logger.Infof("Shutting down service ...")
		cancel()
		// Wait until the main shutdown path completes.
		<-done
	})

	if *chuserto != "" {
		err = chuser(*chuserto, cfg.AdminListen)
		if err != nil {
			n.stop()
			logger.Errorln("Unable to change process user:", err)
			return 1
		}
	}

	// Promise final modes of operation.  At this point, if at all:
	// - raw socket is created/open
	// - admin socket is created/open
	// - privileges are dropped to non-root user
	//
	// Peers, InterfacePeers, Listen can be UNIX sockets;
	// Go's net.Listen.Close() deletes files on shutdown.
	promises := []string{"stdio", "rpath", "cpath", "inet", "unix", "dns"}
	if len(cfg.MulticastInterfaces) > 0 {
		promises = append(promises, "mcast")
	}
	if err := protect.Pledge(strings.Join(promises, " ")); err != nil {
		n.stop()
		logger.Errorf("Unable to apply process restrictions %v: %v", promises, err)
		return 1
	}

	if notifyFd != nil && *notifyFd > 2 { // never stdin, stdout or stderr
		f := os.NewFile(uintptr(*notifyFd), "notifyfd")
		if _, err := f.Write([]byte{0x0a}); err != nil {
			logger.Warnln("Unable to notify service manager:", err)
		}
		if err := f.Close(); err != nil {
			logger.Warnln("Unable to close service-manager notification descriptor:", err)
		}
	}

	// Block until we are told to shut down.
	<-ctx.Done()

	// Shut down the node.
	n.stop()
	return 0
}

// warnIfConfigFilePermissionsAreUnsafe logs a warning (never a fatal error -
// an operator's existing working setup must keep working) when a file that
// can contain a node's private key - the config file itself, or a
// PrivateKeyPath target - is readable or writable by users other than its
// owner. It is a no-op on platforms where this kind of check isn't
// meaningful (see config.FilePermissionsAreUnsafe), and it never logs the
// key material itself, only the path and the fact that it looks unsafe.
func warnIfConfigFilePermissionsAreUnsafe(path string, logger *log.Logger) {
	unsafe, checked, err := config.FilePermissionsAreUnsafe(path)
	if err != nil || !checked {
		return
	}
	if unsafe {
		logger.Warnf("%s is accessible to other users or writable by its group - it may contain your node's private key. Restrict it, for example chmod 600 %s (or 640 with a dedicated service group).", path, path)
	}
}

func setLogLevel(loglevel string, logger *log.Logger) {
	levels := [...]string{"error", "warn", "info", "debug", "trace"}
	loglevel = strings.ToLower(loglevel)

	contains := func() bool {
		for _, l := range levels {
			if l == loglevel {
				return true
			}
		}
		return false
	}

	if !contains() { // set default log level
		logger.Infoln("Loglevel parse failed. Set default level(info)")
		loglevel = "info"
	}

	for _, l := range levels {
		logger.EnableLevel(l)
		if l == loglevel {
			break
		}
	}
}
