package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"labelprint/internal/phomemo"
	"labelprint/internal/render"
	"labelprint/internal/transport"
)

func init() {
	scanTime = time.Second // the fake answers at once
	openClassic = func(string) (transport.Conn, error) { return nil, errors.New("no real radio in tests") }
}

const (
	adapterPath = "/org/bluez/hci0"
	devPath     = adapterPath + "/dev_AA_BB_CC_DD_EE_FF"
	servPath    = devPath + "/service0010"
	writePath   = servPath + "/char0011"
	notifyPath  = servPath + "/char0013"
)

type props = map[string]dbus.Variant

// fakeBlueZ plays both the BlueZ service and a printer behind it.
type fakeBlueZ struct {
	bus  *dbus.Conn
	name string // the printer's Bluetooth name

	mu        sync.Mutex
	scanning  bool
	connected bool
	failures  int // connection attempts to refuse
	refused   int
	cancel    bool // answer jobs with "cancelled"
	got       []byte
	biggest   int
	finals    int // disconnects
}

func (f *fakeBlueZ) GetManagedObjects() (map[dbus.ObjectPath]map[string]props, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := dbus.MakeVariant
	out := map[dbus.ObjectPath]map[string]props{
		adapterPath: {"org.bluez.Adapter1": {"Powered": v(true)}},
	}
	dev := props{"Address": v("AA:BB:CC:DD:EE:FF"), "Name": v(f.name), "Connected": v(f.connected), "ServicesResolved": v(f.connected)}
	if f.scanning {
		dev["RSSI"] = v(int16(-50))
		out[adapterPath+"/dev_11_22_33_44_55_66"] = map[string]props{"org.bluez.Device1": {
			"Address": v("11:22:33:44:55:66"), "Name": v("wyze_hub"), "RSSI": v(int16(-40))}}
	}
	out[devPath] = map[string]props{"org.bluez.Device1": dev}
	if f.connected {
		out[servPath] = map[string]props{"org.bluez.GattService1": {"UUID": v("0000ff00-0000-1000-8000-00805f9b34fb")}}
		char := func(id string, flags ...string) map[string]props {
			return map[string]props{"org.bluez.GattCharacteristic1": {
				"UUID": v("0000" + id + "-0000-1000-8000-00805f9b34fb"), "Service": v(dbus.ObjectPath(servPath)),
				"Flags": v(flags), "MTU": v(uint16(103))}}
		}
		out[servPath+"/char0010"] = char("ff01", "write")
		out[writePath] = char("ff02", "write", "write-without-response")
		out[notifyPath] = char("ff03", "notify")
	}
	return out, nil
}

func (f *fakeBlueZ) SetDiscoveryFilter(map[string]dbus.Variant) *dbus.Error { return nil }
func (f *fakeBlueZ) StartDiscovery() *dbus.Error                            { return f.set(&f.scanning, true) }
func (f *fakeBlueZ) StopDiscovery() *dbus.Error                             { return f.set(&f.scanning, false) }
func (f *fakeBlueZ) StartNotify() *dbus.Error                               { return nil }

func (f *fakeBlueZ) set(b *bool, v bool) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	*b = v
	return nil
}

func (f *fakeBlueZ) Connect() *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refused < f.failures {
		f.refused++
		return dbus.NewError("org.bluez.Error.Failed", []any{"le-connection-abort-by-local"})
	}
	f.connected = true
	return nil
}

func (f *fakeBlueZ) Disconnect() *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connected = false
	f.finals++
	return nil
}

func (f *fakeBlueZ) reply(b ...byte) {
	_ = f.bus.Emit(notifyPath, "org.freedesktop.DBus.Properties.PropertiesChanged",
		"org.bluez.GattCharacteristic1", props{"Value": dbus.MakeVariant(b)}, []string{})
}

func (f *fakeBlueZ) WriteValue(data []byte, _ map[string]dbus.Variant) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, data...)
	f.biggest = max(f.biggest, len(data))
	switch {
	case bytes.Equal(data, []byte{0x1f, 0x11, 0x08}):
		f.reply(0x1a, 0x04, 0x5a)
	case bytes.Equal(data, []byte{0x1f, 0x11, 0x11}):
		f.reply(0x1a, 0x06, 0x88)
	case bytes.HasSuffix(f.got, []byte{0x1f, 0xf0, 0x05, 0, 0x1f, 0xf0, 0x03, 0}):
		if f.cancel {
			f.reply(0x1a, 0x0b, 0xb8)
		} else {
			f.reply(0x1a, 0x0f) // split across two notifications
			f.reply(0x0c)
		}
	}
	return nil
}

func startFake(t *testing.T, name string) *fakeBlueZ {
	t.Helper()
	conf := filepath.Join(t.TempDir(), "bus.conf")
	sock := filepath.Join(t.TempDir(), "bus")
	if err := os.WriteFile(conf, []byte(`<busconfig><type>custom</type><listen>unix:path=`+sock+`</listen>
<policy context="default"><allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o644); err != nil {
		t.Fatal(err)
	}
	daemon := exec.Command("dbus-daemon", "--nofork", "--print-address", "--config-file="+conf)
	stdout, err := daemon.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := daemon.Start(); err != nil {
		t.Skip("needs dbus-daemon:", err)
	}
	t.Cleanup(func() { _ = daemon.Process.Kill(); _ = daemon.Wait() })
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		t.Fatal("dbus-daemon did not start:", err)
	}
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path="+sock)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	f := &fakeBlueZ{bus: bus, name: name}
	for path, iface := range map[dbus.ObjectPath]string{
		"/": "org.freedesktop.DBus.ObjectManager", adapterPath: "org.bluez.Adapter1", devPath: "org.bluez.Device1",
		writePath: "org.bluez.GattCharacteristic1", notifyPath: "org.bluez.GattCharacteristic1",
	} {
		if err := bus.Export(f, path, iface); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := bus.RequestName("org.bluez", dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal("cannot own org.bluez:", r, err)
	}
	return f
}

func cli(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(context.Background(), args, strings.NewReader("from stdin\n"), &out, &out)
	t.Logf("labelprint %q\n%s(err: %v)", args, out.String(), err)
	return out.String(), err
}

func TestPrintOverBLE(t *testing.T) {
	f := startFake(t, "M110_TEST")
	f.failures = 1 // the first connection often fails in practice
	if _, err := cli(t, "setup", "--density", "8"); err != nil {
		t.Fatal(err)
	}
	out, err := cli(t, "print", "Box 12", "--qr", "https://example.com", "--copies", "2")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "did not confirm") {
		t.Error("completion report missed")
	}

	m := phomemo.ByID("m110")
	bmp, _, err := render.Draw(render.Label{Text: "Box 12", QR: "https://example.com", Margin: 8}, 320, 240, 203)
	if err != nil {
		t.Fatal(err)
	}
	steps, err := phomemo.Build(m, bmp, phomemo.Options{Density: 8})
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for _, s := range steps {
		want = append(want, s.Data...)
	}
	want = append(want, want...)
	f.mu.Lock()
	defer f.mu.Unlock()
	if !bytes.Equal(f.got, want) {
		t.Errorf("printer received %d bytes, want %d", len(f.got), len(want))
	}
	if f.biggest > 100 {
		t.Errorf("wrote %d bytes at once over a 103-byte MTU", f.biggest)
	}
	if f.refused != 1 || f.connected || f.finals == 0 {
		t.Errorf("refused %d, still connected %v", f.refused, f.connected)
	}
}

func TestPrinterCancels(t *testing.T) {
	f := startFake(t, "M110")
	f.cancel = true
	if _, err := cli(t, "print", "x"); err != phomemo.ErrCancelled {
		t.Errorf("got %v", err)
	}
}

func TestInfoAndScan(t *testing.T) {
	startFake(t, "D30")
	out, err := cli(t, "info")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"d30", "90%", "out", "(no reply)"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "cover") {
		t.Error("shows the D30's meaningless cover status")
	}
	if out, err = cli(t, "scan"); err != nil || !strings.Contains(out, "model d30") || strings.Count(out, "<-") != 1 {
		t.Error("scan:", err)
	}
}

func TestUnknownModelIsNotGuessed(t *testing.T) {
	f := startFake(t, "Q199E45K1234567")
	if _, err := cli(t, "print", "x"); err == nil || !strings.Contains(err.Error(), "--model") {
		t.Errorf("got %v", err)
	}
	if len(f.got) > 0 {
		t.Error("wrote to a printer of unknown model")
	}
}

func TestOfflineOutput(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	png, bin := filepath.Join(dir, "a.png"), filepath.Join(dir, "a.bin")
	if _, err := cli(t, "print", "-", "--model", "d30", "--preview", png); err != nil {
		t.Fatal(err)
	}
	if _, err := cli(t, "print", "--model=d30", `one\ntwo`, "--via", bin, "--", "--three"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bin)
	if err != nil || !bytes.Contains(data, []byte{0x1d, 0x76, 0x30, 0, 12, 0, 0x40, 1}) {
		t.Error("job file:", len(data), err)
	}
	for _, args := range [][]string{
		{"print", "x", "--model", "zzz", "--preview", png},
		{"print", "x", "--preview", png},
		{"print", "x", "--model", "d30", "--size", "NaNx12", "--preview", png},
		{"print", "x", "--model", "d30", "--copies", "0", "--preview", png},
		{"print", "--model", "d30", "--preview", png},
		{"print", "x", "--model", "d30", "--start", "-1", "--preview", png},
		{"frobnicate"},
		{"scan", "extra"},
	} {
		if _, err := cli(t, args...); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
}

func TestD30PrefersClassic(t *testing.T) {
	f := startFake(t, "D30")
	job := filepath.Join(t.TempDir(), "job")
	real := openClassic
	defer func() { openClassic = real }()
	openClassic = func(addr string) (transport.Conn, error) {
		if addr != "AA:BB:CC:DD:EE:FF" {
			t.Errorf("dialled %q", addr)
		}
		return transport.OpenFile(job)
	}
	if _, err := cli(t, "print", "x"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(job); err != nil || st.Size() < 3840 {
		t.Error("job did not go over classic Bluetooth", err)
	}
	if len(f.got) > 0 {
		t.Error("also printed over LE")
	}
}
