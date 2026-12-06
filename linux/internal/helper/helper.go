// Package helper is the privileged half of the desktop client. The native
// window runs as the desktop user; this service runs as root (started with
// pkexec) and owns the tunnel, adb, routing and DNS work. The two halves talk
// newline-free JSON-RPC over the helper's stdin/stdout, so no port is opened and
// no extra daemon is installed.
package helper

import (
	"context"
	"io"
	"net/rpc"
	"net/rpc/jsonrpc"
	"sync"

	"github.com/MogaleAlpheus/ShareNet/linux/internal/adb"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/discovery"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/logx"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/netcfg"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/stats"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/tunnel"
)

// ServiceName is the net/rpc receiver name. The client addresses methods as
// "ShareNet.Status", and so on.
const ServiceName = "ShareNet"

// Traffic is one point-in-time view of the session counters.
type Traffic struct {
	Download     int64         `json:"download"`
	Upload       int64         `json:"upload"`
	DownloadRate float64       `json:"downloadRate"`
	UploadRate   float64       `json:"uploadRate"`
	PeakDownload float64       `json:"peakDownload"`
	PeakUpload   float64       `json:"peakUpload"`
	Duration     float64       `json:"duration"`
	History      []stats.Point `json:"history"`
}

// Status is everything the window polls: tunnel state, live traffic and the
// recent activity log.
type Status struct {
	State     string       `json:"state"`
	Status    string       `json:"status"`
	Transport string       `json:"transport"`
	Error     string       `json:"error,omitempty"`
	Traffic   Traffic      `json:"traffic"`
	Logs      []logx.Entry `json:"logs"`
	Root      bool         `json:"root"`
	Engine    bool         `json:"engine"`
}

// Device is one adb device as the window needs it.
type Device struct {
	Serial  string `json:"serial"`
	Model   string `json:"model"`
	State   string `json:"state"`
	Display string `json:"display"`
	Usable  bool   `json:"usable"`
}

// Adapter is one network interface.
type Adapter struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Prefix   string `json:"prefix"`
	Gateway  string `json:"gateway"`
	Wireless bool   `json:"wireless"`
	Display  string `json:"display"`
}

// Phone is one discovered phone.
type Phone struct {
	IP      string `json:"ip"`
	Port    int    `json:"port"`
	Model   string `json:"model"`
	Display string `json:"display"`
}

// ConnectUSBArgs asks the helper to connect over adb.
type ConnectUSBArgs struct {
	Serial string `json:"serial"`
}

// ConnectWiFiArgs asks the helper to connect over Wi-Fi. Token is the password
// shown in the phone app.
type ConnectWiFiArgs struct {
	Host    string `json:"host"`
	Token   string `json:"token"`
	Adapter string `json:"adapter"`
	Find    bool   `json:"find"`
	Hotspot bool   `json:"hotspot"`
}

// DiscoverArgs asks the helper to search one interface.
type DiscoverArgs struct {
	Adapter string `json:"adapter"`
}

// Empty is the reply for methods that only report success through an error.
type Empty struct{}

// Controller is the privileged surface the helper serves.
type Controller interface {
	State() (tunnel.State, string, error)
	Transport() string
	ConnectUSB(ctx context.Context, serial, token string) error
	ConnectWiFi(ctx context.Context, host, token, adapter string, find, hotspot bool) error
	Disconnect(ctx context.Context)
	Devices(ctx context.Context) ([]adb.Device, error)
	Adapters(ctx context.Context) ([]netcfg.Adapter, error)
	Discover(ctx context.Context, adapter string) ([]discovery.Phone, error)
	Snapshot() stats.Snapshot
	Logs(n int) []logx.Entry
}

// Options configures the server.
type Options struct {
	Controller      Controller
	Context         context.Context
	EngineAvailable bool
	Logf            func(string, ...any)
}

// Server implements the RPC methods.
type Server struct {
	controller      Controller
	ctx             context.Context
	engineAvailable bool
	logf            func(string, ...any)
}

func (s *Server) status() Status {
	if s.logf == nil {
		s.logf = func(string, ...any) {}
	}

	state, message, lastErr := s.controller.State()
	snapshot := s.controller.Snapshot()

	result := Status{
		State:     state.String(),
		Status:    message,
		Transport: s.controller.Transport(),
		Traffic: Traffic{
			Download:     snapshot.Download,
			Upload:       snapshot.Upload,
			DownloadRate: snapshot.DownloadRate,
			UploadRate:   snapshot.UploadRate,
			PeakDownload: snapshot.PeakDownload,
			PeakUpload:   snapshot.PeakUpload,
			Duration:     snapshot.Duration.Seconds(),
			History:      snapshot.History,
		},
		Logs:   s.controller.Logs(150),
		Root:   true,
		Engine: s.engineAvailable,
	}
	if lastErr != nil {
		result.Error = lastErr.Error()
	}
	return result
}

// Status returns the current tunnel state and traffic.
func (s *Server) Status(_ Empty, reply *Status) error {
	*reply = s.status()
	return nil
}

// Devices lists the phones attached over USB.
func (s *Server) Devices(_ Empty, reply *[]Device) error {
	devices, err := s.controller.Devices(s.ctx)
	if err != nil {
		return err
	}
	result := make([]Device, len(devices))
	for i, device := range devices {
		result[i] = Device{
			Serial:  device.Serial,
			Model:   device.Model,
			State:   device.State,
			Display: device.DisplayName(),
			Usable:  device.Usable(),
		}
	}
	*reply = result
	return nil
}

// Adapters lists the network interfaces the Wi-Fi picker can use.
func (s *Server) Adapters(_ Empty, reply *[]Adapter) error {
	adapters, err := s.controller.Adapters(s.ctx)
	if err != nil {
		return err
	}
	result := make([]Adapter, len(adapters))
	for i, adapter := range adapters {
		result[i] = Adapter{
			Name:     adapter.Name,
			Address:  adapter.Address,
			Prefix:   adapter.Prefix,
			Gateway:  adapter.Gateway,
			Wireless: adapter.Wireless,
			Display:  adapter.Display(),
		}
	}
	*reply = result
	return nil
}

// Discover looks for phones on the network.
func (s *Server) Discover(args DiscoverArgs, reply *[]Phone) error {
	phones, err := s.controller.Discover(s.ctx, args.Adapter)
	if err != nil {
		return err
	}
	result := make([]Phone, len(phones))
	for i, phone := range phones {
		result[i] = Phone{
			IP:      phone.IP.String(),
			Port:    phone.Port,
			Model:   phone.Model,
			Display: phone.String(),
		}
	}
	*reply = result
	return nil
}

// ConnectUSB opens the tunnel over adb.
func (s *Server) ConnectUSB(args ConnectUSBArgs, reply *Empty) error {
	return s.controller.ConnectUSB(s.ctx, args.Serial, "")
}

// ConnectWiFi opens the tunnel over Wi-Fi.
func (s *Server) ConnectWiFi(args ConnectWiFiArgs, reply *Empty) error {
	return s.controller.ConnectWiFi(s.ctx, args.Host, args.Token, args.Adapter, args.Find, args.Hotspot)
}

// Disconnect stops the tunnel and restores networking.
func (s *Server) Disconnect(_ Empty, reply *Empty) error {
	s.controller.Disconnect(s.ctx)
	return nil
}

// Serve answers RPC calls until stdin closes.
func Serve(conn io.ReadWriteCloser, options Options) error {
	if options.Context == nil {
		options.Context = context.Background()
	}
	server := &Server{
		controller:      options.Controller,
		ctx:             options.Context,
		engineAvailable: options.EngineAvailable,
		logf:            options.Logf,
	}

	rpcServer := rpc.NewServer()
	if err := rpcServer.RegisterName(ServiceName, server); err != nil {
		return err
	}
	rpcServer.ServeCodec(jsonrpc.NewServerCodec(conn))
	return nil
}

// Client is the unprivileged half's handle to a running helper.
type Client struct {
	rpc  *rpc.Client
	conn io.Closer
}

// NewClient wraps a connection to a helper.
func NewClient(conn io.ReadWriteCloser) *Client {
	return &Client{rpc: rpc.NewClientWithCodec(jsonrpc.NewClientCodec(conn)), conn: conn}
}

// Close drops the connection. The helper exits when it sees EOF.
func (c *Client) Close() error {
	if c == nil || c.rpc == nil {
		return nil
	}
	if c.conn != nil {
		_ = c.conn.Close()
	}
	return c.rpc.Close()
}

// Status returns the current tunnel state.
func (c *Client) Status() (Status, error) {
	var reply Status
	err := c.rpc.Call(ServiceName+".Status", Empty{}, &reply)
	return reply, err
}

// Devices lists phones attached over USB.
func (c *Client) Devices() ([]Device, error) {
	var reply []Device
	err := c.rpc.Call(ServiceName+".Devices", Empty{}, &reply)
	return reply, err
}

// Adapters lists network interfaces.
func (c *Client) Adapters() ([]Adapter, error) {
	var reply []Adapter
	err := c.rpc.Call(ServiceName+".Adapters", Empty{}, &reply)
	return reply, err
}

// Discover looks for phones on the network.
func (c *Client) Discover(adapter string) ([]Phone, error) {
	var reply []Phone
	err := c.rpc.Call(ServiceName+".Discover", DiscoverArgs{Adapter: adapter}, &reply)
	return reply, err
}

// ConnectUSB opens the tunnel over adb.
func (c *Client) ConnectUSB(serial string) error {
	return c.rpc.Call(ServiceName+".ConnectUSB", ConnectUSBArgs{Serial: serial}, &Empty{})
}

// ConnectWiFi opens the tunnel over Wi-Fi.
func (c *Client) ConnectWiFi(host, token, adapter string, find, hotspot bool) error {
	return c.rpc.Call(ServiceName+".ConnectWiFi", ConnectWiFiArgs{
		Host: host, Token: token, Adapter: adapter, Find: find, Hotspot: hotspot,
	}, &Empty{})
}

// Disconnect stops the tunnel.
func (c *Client) Disconnect() error {
	return c.rpc.Call(ServiceName+".Disconnect", Empty{}, &Empty{})
}

// StdioConn turns os.Stdin and os.Stdout into one read-write stream.
type StdioConn struct {
	Reader io.Reader
	Writer io.Writer
}

func (c StdioConn) Read(p []byte) (int, error)  { return c.Reader.Read(p) }
func (c StdioConn) Write(p []byte) (int, error) { return c.Writer.Write(p) }
func (c StdioConn) Close() error                { return nil }

// WithEOF calls onClose the first time the connection reports a read error.
// The desktop window uses it to cancel an in-flight connect immediately when
// the window dies, instead of leaving a half-built tunnel behind.
func WithEOF(conn io.ReadWriteCloser, onClose func()) io.ReadWriteCloser {
	if onClose == nil {
		return conn
	}
	return &eofConn{ReadWriteCloser: conn, onClose: onClose}
}

type eofConn struct {
	io.ReadWriteCloser
	once    sync.Once
	onClose func()
}

func (c *eofConn) Read(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Read(p)
	if err != nil {
		c.once.Do(c.onClose)
	}
	return n, err
}
