package helper

import (
	"context"
	"net"
	"testing"

	"github.com/MogaleAlpheus/ShareNet/linux/internal/adb"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/discovery"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/logx"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/netcfg"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/stats"
	"github.com/MogaleAlpheus/ShareNet/linux/internal/tunnel"
)

type fakeController struct {
	state        tunnel.State
	status       string
	lastErr      error
	transport    string
	usbSerial    string
	wifiHost     string
	disconnected bool
}

func (f *fakeController) State() (tunnel.State, string, error) {
	return f.state, f.status, f.lastErr
}

func (f *fakeController) Transport() string { return f.transport }

func (f *fakeController) ConnectUSB(_ context.Context, serial, _ string) error {
	f.usbSerial = serial
	f.state = tunnel.StateConnected
	f.transport = "usb"
	return nil
}

func (f *fakeController) ConnectWiFi(_ context.Context, host, _ string, _ string, _ bool, _ bool) error {
	f.wifiHost = host
	f.state = tunnel.StateConnected
	f.transport = "wifi"
	return nil
}

func (f *fakeController) Disconnect(context.Context) {
	f.disconnected = true
	f.state = tunnel.StateStopped
}

func (f *fakeController) Devices(context.Context) ([]adb.Device, error) {
	return []adb.Device{{Serial: "abc", State: "device", Model: "Pixel"}}, nil
}

func (f *fakeController) Adapters(context.Context) ([]netcfg.Adapter, error) {
	return []netcfg.Adapter{{Name: "wlan0", Address: "192.168.1.2", Wireless: true}}, nil
}

func (f *fakeController) Discover(context.Context, string) ([]discovery.Phone, error) {
	return []discovery.Phone{{IP: net.ParseIP("192.168.1.20"), Port: 1080, Model: "Pixel"}}, nil
}

func (f *fakeController) Snapshot() stats.Snapshot {
	return stats.Snapshot{Download: 10, Upload: 20, DownloadRate: 1.5}
}

func (f *fakeController) Logs(int) []logx.Entry {
	return []logx.Entry{{Level: "INFO", Message: "ready"}}
}

func startTestHelper(t *testing.T, controller *fakeController) *Client {
	t.Helper()
	serverSide, clientSide := net.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- Serve(serverSide, Options{
			Controller:      controller,
			Context:         context.Background(),
			EngineAvailable: true,
		})
	}()
	client := NewClient(clientSide)
	t.Cleanup(func() {
		_ = client.Close()
		select {
		case <-done:
		default:
		}
	})
	return client
}

func TestStatusRoundTrip(t *testing.T) {
	controller := &fakeController{state: tunnel.StateConnected, status: "tunnel is up", transport: "usb"}
	client := startTestHelper(t, controller)

	status, err := client.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if status.State != "Connected" || status.Status != "tunnel is up" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if !status.Root || !status.Engine {
		t.Fatalf("expected root and engine flags, got %+v", status)
	}
	if status.Traffic.Download != 10 || status.Traffic.UploadRate != 0 || status.Traffic.DownloadRate != 1.5 {
		t.Fatalf("unexpected traffic: %+v", status.Traffic)
	}
	if len(status.Logs) != 1 || status.Logs[0].Message != "ready" {
		t.Fatalf("unexpected logs: %+v", status.Logs)
	}
}

func TestConnectAndLists(t *testing.T) {
	controller := &fakeController{}
	client := startTestHelper(t, controller)

	if err := client.ConnectUSB("serial-1"); err != nil {
		t.Fatalf("ConnectUSB: %v", err)
	}
	if controller.usbSerial != "serial-1" {
		t.Fatalf("serial not forwarded: %q", controller.usbSerial)
	}

	if err := client.ConnectWiFi("192.168.1.20", "secret", "wlan0", true, false); err != nil {
		t.Fatalf("ConnectWiFi: %v", err)
	}
	if controller.wifiHost != "192.168.1.20" {
		t.Fatalf("host not forwarded: %q", controller.wifiHost)
	}

	devices, err := client.Devices()
	if err != nil || len(devices) != 1 || devices[0].Serial != "abc" {
		t.Fatalf("Devices: %v %+v", err, devices)
	}
	if !devices[0].Usable || devices[0].Display == "" {
		t.Fatalf("device not decorated: %+v", devices[0])
	}

	adapters, err := client.Adapters()
	if err != nil || len(adapters) != 1 || adapters[0].Name != "wlan0" {
		t.Fatalf("Adapters: %v %+v", err, adapters)
	}
	if adapters[0].Display == "" {
		t.Fatalf("adapter not decorated: %+v", adapters[0])
	}

	phones, err := client.Discover("wlan0")
	if err != nil || len(phones) != 1 || phones[0].IP != "192.168.1.20" {
		t.Fatalf("Discover: %v %+v", err, phones)
	}

	if err := client.Disconnect(); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if !controller.disconnected {
		t.Fatal("disconnect was not forwarded")
	}
}
