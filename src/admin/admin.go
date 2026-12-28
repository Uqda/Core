package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Uqda/Core/src/core"
)

// AdminSocket serves the unauthenticated administrative API. Its listener must
// be restricted to trusted local users or protected by an external control.
type AdminSocket struct {
	core     *core.Core
	log      core.Logger
	listener net.Listener
	handlers map[string]handler
	done     chan struct{}
	config   struct {
		listenaddr ListenAddress
	}
}

// AdminSocketRequest is one JSON command submitted to the admin API.
type AdminSocketRequest struct {
	Name      string          `json:"request"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	KeepAlive bool            `json:"keepalive,omitempty"`
}

// AdminSocketResponse is one JSON response returned by the admin API.
type AdminSocketResponse struct {
	Status   string             `json:"status"`
	Error    string             `json:"error,omitempty"`
	Request  AdminSocketRequest `json:"request"`
	Response json.RawMessage    `json:"response"`
}

type handler struct {
	desc    string              // What does the endpoint do?
	args    []string            // List of human-readable argument names
	handler core.AddHandlerFunc // First is input map, second is output
}

// ListResponse contains the registered admin commands.
type ListResponse struct {
	List []ListEntry `json:"list"`
}

// ListEntry documents one registered admin command.
type ListEntry struct {
	Command     string   `json:"command"`
	Description string   `json:"description"`
	Fields      []string `json:"fields,omitempty"`
}

// AddHandler is called for each admin function to add the handler and help documentation to the API.
func (a *AdminSocket) AddHandler(name, desc string, args []string, handlerfunc core.AddHandlerFunc) error {
	if _, ok := a.handlers[strings.ToLower(name)]; ok {
		return errors.New("handler already exists")
	}
	a.handlers[strings.ToLower(name)] = handler{
		desc:    desc,
		args:    args,
		handler: handlerfunc,
	}
	return nil
}

// New starts an AdminSocket for c. It returns nil when the listener is disabled.
func New(c *core.Core, log core.Logger, opts ...SetupOption) (*AdminSocket, error) {
	a := &AdminSocket{
		core:     c,
		log:      log,
		handlers: make(map[string]handler),
	}
	for _, opt := range opts {
		a._applyOption(opt)
	}
	if a.config.listenaddr == "none" || a.config.listenaddr == "" {
		return nil, nil
	}

	listenaddr := string(a.config.listenaddr)
	u, err := url.Parse(listenaddr)
	if err == nil {
		switch strings.ToLower(u.Scheme) {
		case "unix":
			if _, err := os.Stat(u.Path); err == nil {
				a.log.Debugln("Admin socket", u.Path, "already exists, trying to clean up")
				_, dialErr := net.DialTimeout("unix", u.Path, time.Second*2)
				inUse := dialErr == nil
				if !inUse {
					var netErr net.Error
					if errors.As(dialErr, &netErr) && netErr.Timeout() {
						inUse = true
					}
				}
				if inUse {
					a.log.Errorln("Admin socket", u.Path, "already exists and is in use by another process")
					os.Exit(1)
				} else {
					if err := os.Remove(u.Path); err == nil {
						a.log.Debugln(u.Path, "was cleaned up")
					} else {
						a.log.Errorln(u.Path, "already exists and was not cleaned up:", err)
						os.Exit(1)
					}
				}
			}
			a.listener, err = net.Listen("unix", u.Path)
			if err == nil {
				abstract := u.Path != "" && u.Path[0] == '@'
				if !abstract {
					if err := os.Chmod(u.Path, 0660); err != nil {
						a.log.Warnln("WARNING:", u.Path, "may have unsafe permissions!")
					}
				}
			}
		case "tcp":
			a.listener, err = net.Listen("tcp", u.Host)
		default:
			a.listener, err = net.Listen("tcp", listenaddr)
		}
	} else {
		a.listener, err = net.Listen("tcp", listenaddr)
	}
	if err != nil {
		a.log.Errorf("Admin socket failed to listen: %v", err)
		os.Exit(1)
	}
	a.log.Infof("%s admin socket listening on %s",
		strings.ToUpper(a.listener.Addr().Network()),
		a.listener.Addr().String())
	a.warnIfListeningPublicly()

	_ = a.AddHandler("list", "List available commands", []string{}, func(_ json.RawMessage) (any, error) {
		res := &ListResponse{}
		for name, handler := range a.handlers {
			res.List = append(res.List, ListEntry{
				Command:     name,
				Description: handler.desc,
				Fields:      handler.args,
			})
		}
		slices.SortStableFunc(res.List, func(i, j ListEntry) int {
			return strings.Compare(i.Command, j.Command)
		})
		return res, nil
	})
	a.done = make(chan struct{})
	go a.listen()
	return a, a.core.SetAdmin(a)
}

// SetupAdminHandlers registers the built-in node administration commands.
func (a *AdminSocket) SetupAdminHandlers() {
	_ = a.AddHandler(
		"getSelf", "Show details about this node", []string{},
		func(in json.RawMessage) (any, error) {
			req := &GetSelfRequest{}
			res := &GetSelfResponse{}
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if err := a.getSelfHandler(req, res); err != nil {
				return nil, err
			}
			return res, nil
		},
	)
	_ = a.AddHandler(
		"getPeers", "Show directly connected peers", []string{"sort"},
		func(in json.RawMessage) (any, error) {
			req := &GetPeersRequest{}
			res := &GetPeersResponse{}
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if err := a.getPeersHandler(req, res); err != nil {
				return nil, err
			}
			return res, nil
		},
	)
	_ = a.AddHandler(
		"getTree", "Show known Tree entries", []string{},
		func(in json.RawMessage) (any, error) {
			req := &GetTreeRequest{}
			res := &GetTreeResponse{}
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if err := a.getTreeHandler(req, res); err != nil {
				return nil, err
			}
			return res, nil
		},
	)
	_ = a.AddHandler(
		"getPaths", "Show established paths through this node", []string{},
		func(in json.RawMessage) (any, error) {
			req := &GetPathsRequest{}
			res := &GetPathsResponse{}
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if err := a.getPathsHandler(req, res); err != nil {
				return nil, err
			}
			return res, nil
		},
	)
	_ = a.AddHandler(
		"getSessions", "Show established traffic sessions with remote nodes", []string{},
		func(in json.RawMessage) (any, error) {
			req := &GetSessionsRequest{}
			res := &GetSessionsResponse{}
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if err := a.getSessionsHandler(req, res); err != nil {
				return nil, err
			}
			return res, nil
		},
	)
	_ = a.AddHandler(
		"addPeer", "Add a peer to the peer list", []string{"uri", "interface"},
		func(in json.RawMessage) (any, error) {
			req := &AddPeerRequest{}
			res := &AddPeerResponse{}
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if err := a.addPeerHandler(req, res); err != nil {
				return nil, err
			}
			return res, nil
		},
	)
	_ = a.AddHandler(
		"removePeer", "Remove a peer from the peer list", []string{"uri", "interface"},
		func(in json.RawMessage) (any, error) {
			req := &RemovePeerRequest{}
			res := &RemovePeerResponse{}
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if err := a.removePeerHandler(req, res); err != nil {
				return nil, err
			}
			return res, nil
		},
	)
}

// warnIfListeningPublicly warns when network reachability, rather than the
// loopback boundary or Unix socket permissions, controls admin API access.
func (a *AdminSocket) warnIfListeningPublicly() {
	tcpAddr, ok := a.listener.Addr().(*net.TCPAddr)
	if !ok || tcpAddr.IP.IsLoopback() {
		return
	}
	a.log.Warnln("WARNING: the admin socket is listening on", tcpAddr.String(),
		"which is not restricted to localhost. The admin API has no authentication of its own - anyone who can reach this address can fully control this node (add/remove peers, read peer and session state, etc.). Only do this if you have your own network-level protection (firewall, VPN, etc.) in place.")
}

// IsStarted returns true if the module has been started.
func (a *AdminSocket) IsStarted() bool {
	select {
	case <-a.done:
		return false
	default:
		return true
	}
}

// Stop will stop the admin API and close the socket.
func (a *AdminSocket) Stop() error {
	if a == nil {
		return nil
	}
	if a.listener != nil {
		select {
		case <-a.done:
		default:
			close(a.done)
		}
		return a.listener.Close()
	}
	return nil
}

// Resource bounds for the admin API. The API is unauthenticated and meant to be
// local, but any local user able to reach it should not be able to exhaust the
// daemon's memory or goroutines with oversized, idle or excessive connections.
const (
	maxAdminConnections  = 64
	maxAdminRequestBytes = 1 << 20 // per request, including JSON framing
	adminIdleTimeout     = 5 * time.Minute
)

// listen is run by start and manages API connections.
func (a *AdminSocket) listen() {
	defer func() { _ = a.listener.Close() }()
	slots := make(chan struct{}, maxAdminConnections)
	for {
		conn, err := a.listener.Accept()
		if err == nil {
			select {
			case slots <- struct{}{}:
				go func() {
					defer func() { <-slots }()
					a.handleRequest(conn)
				}()
			default:
				a.log.Debugln("Admin socket: too many concurrent connections, rejecting one")
				_ = conn.Close()
			}
		} else {
			select {
			case <-a.done:
				return
			default:
			}
		}
	}
}

// handleRequest calls the request handler for each request sent to the admin API.
func (a *AdminSocket) handleRequest(conn net.Conn) {
	limited := &requestLimitReader{r: conn, remaining: maxAdminRequestBytes}
	decoder := json.NewDecoder(limited)
	decoder.DisallowUnknownFields()

	encoder := json.NewEncoder(conn)
	encoder.SetIndent("", "  ")

	defer conn.Close()

	for {
		var err error
		var buf json.RawMessage
		var req AdminSocketRequest
		var resp AdminSocketResponse
		req.Arguments = []byte("{}")
		limited.remaining = maxAdminRequestBytes
		if err := conn.SetReadDeadline(time.Now().Add(adminIdleTimeout)); err != nil {
			a.log.Debugln("Admin socket deadline error:", err)
			return
		}
		if err := func() error {
			if err = decoder.Decode(&buf); err != nil {
				if errors.Is(err, errAdminRequestTooLarge) {
					return err
				}
				return fmt.Errorf("failed to find request")
			}
			if err = json.Unmarshal(buf, &req); err != nil {
				return fmt.Errorf("failed to unmarshal request")
			}
			resp.Request = req
			if req.Name == "" {
				return fmt.Errorf("no request specified")
			}
			reqname := strings.ToLower(req.Name)
			handler, ok := a.handlers[reqname]
			if !ok {
				return fmt.Errorf("unknown action '%s', try 'list' for help", reqname)
			}
			if bytes.Equal(bytes.TrimSpace(req.Arguments), []byte("null")) {
				req.Arguments = json.RawMessage("{}")
			}
			res, err := handler.handler(req.Arguments)
			if err != nil {
				return err
			}
			if resp.Response, err = json.Marshal(res); err != nil {
				return fmt.Errorf("failed to marshal response: %w", err)
			}
			resp.Status = "success"
			return nil
		}(); err != nil {
			resp.Status = "error"
			resp.Error = err.Error()
		}
		if err = encoder.Encode(resp); err != nil {
			a.log.Debugln("Encode error:", err)
		}
		if resp.Error == errAdminRequestTooLarge.Error() || !req.KeepAlive {
			break
		} else {
			continue
		}
	}
}

var errAdminRequestTooLarge = fmt.Errorf("request exceeds %d bytes", maxAdminRequestBytes)

// requestLimitReader fails reads once more than remaining bytes have been
// consumed since the limit was last reset for a new request.
type requestLimitReader struct {
	r         io.Reader
	remaining int64
}

func (l *requestLimitReader) Read(p []byte) (int, error) {
	if l.remaining <= 0 {
		return 0, errAdminRequestTooLarge
	}
	if int64(len(p)) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.r.Read(p)
	l.remaining -= int64(n)
	return n, err
}

// DataUnit formats byte counts for human-readable control output.
type DataUnit uint64

func (d DataUnit) String() string {
	switch {
	case d >= 1024*1024*1024*1024:
		return fmt.Sprintf("%2.1fTB", float64(d)/1024/1024/1024/1024)
	case d >= 1024*1024*1024:
		return fmt.Sprintf("%2.1fGB", float64(d)/1024/1024/1024)
	case d >= 1024*1024:
		return fmt.Sprintf("%2.1fMB", float64(d)/1024/1024)
	case d >= 100:
		return fmt.Sprintf("%2.1fKB", float64(d)/1024)
	default:
		return fmt.Sprintf("%dB", d)
	}
}
