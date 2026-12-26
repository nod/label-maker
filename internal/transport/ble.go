package transport

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	bluez    = "org.bluez"
	adapter1 = bluez + ".Adapter1"
	device1  = bluez + ".Device1"
	gattChar = bluez + ".GattCharacteristic1"
	gattServ = bluez + ".GattService1"
)

func short(id string) string { return "0000" + id + "-0000-1000-8000-00805f9b34fb" }

var (
	writeUUID  = short("ff02")
	notifyUUID = short("ff03")
	// Services these printers are known to use, preferred first.
	services = []string{short("ff00"), short("ffe0"), short("ae30"), "49535343-fe7d-4ae5-8fa9-9fafd205e455"}
)

// Device is a Bluetooth device seen in a scan.
type Device struct {
	Addr, Name string
	RSSI       int16
	path       dbus.ObjectPath
	connected  bool
}

type objects map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func get[T any](props map[string]dbus.Variant, key string) (v T) {
	v, _ = props[key].Value().(T)
	return
}

// Bluetooth talks to the system's BlueZ service.
type Bluetooth struct {
	bus     *dbus.Conn
	adapter dbus.ObjectPath
}

func OpenBluetooth() (*Bluetooth, error) {
	bus, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, fmt.Errorf("Bluetooth service: %w", err)
	}
	b := &Bluetooth{bus: bus}
	objs, err := b.objects()
	if err != nil {
		bus.Close()
		return nil, fmt.Errorf("Bluetooth service: %w", err)
	}
	for path, ifaces := range objs {
		if a, ok := ifaces[adapter1]; ok && (b.adapter == "" || path < b.adapter) {
			if !get[bool](a, "Powered") {
				err = errors.New("Bluetooth is switched off (try: bluetoothctl power on)")
				continue
			}
			b.adapter = path
		}
	}
	if b.adapter == "" {
		bus.Close()
		return nil, cmp.Or(err, errors.New("no Bluetooth adapter found"))
	}
	return b, nil
}

func (b *Bluetooth) Close() error { return b.bus.Close() }

func (b *Bluetooth) call(ctx context.Context, path dbus.ObjectPath, method string, args ...any) error {
	return b.bus.Object(bluez, path).CallWithContext(ctx, method, 0, args...).Err
}

func (b *Bluetooth) objects() (objs objects, err error) {
	err = b.bus.Object(bluez, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs)
	return
}

// devices lists what BlueZ knows about; nearby devices have a signal strength.
func (b *Bluetooth) devices() ([]Device, error) {
	objs, err := b.objects()
	if err != nil {
		return nil, err
	}
	var out []Device
	for path, ifaces := range objs {
		p, ok := ifaces[device1]
		if !ok || !strings.HasPrefix(string(path), string(b.adapter)+"/") {
			continue
		}
		out = append(out, Device{
			Addr: get[string](p, "Address"), Name: get[string](p, "Name"), RSSI: get[int16](p, "RSSI"),
			path: path, connected: get[bool](p, "Connected"),
		})
	}
	return out, nil
}

// Scan looks for devices until the time is up or until returns true. Results
// are nearby devices, strongest first.
func (b *Bluetooth) Scan(ctx context.Context, d time.Duration, until func(Device) bool) ([]Device, error) {
	filter := map[string]any{"Transport": "auto", "DuplicateData": false}
	if err := b.call(ctx, b.adapter, adapter1+".SetDiscoveryFilter", filter); err != nil {
		return nil, fmt.Errorf("Bluetooth scan: %w", err)
	}
	if err := b.call(ctx, b.adapter, adapter1+".StartDiscovery"); err != nil {
		return nil, fmt.Errorf("Bluetooth scan: %w", err)
	}
	defer b.call(context.Background(), b.adapter, adapter1+".StopDiscovery")

	deadline := time.Now().Add(d)
	for {
		all, err := b.devices()
		if err != nil {
			return nil, err
		}
		near := slices.DeleteFunc(all, func(d Device) bool { return d.RSSI == 0 && !d.connected })
		if time.Now().After(deadline) || until != nil && slices.ContainsFunc(near, until) {
			slices.SortFunc(near, func(x, y Device) int {
				return cmp.Or(cmp.Compare(y.RSSI, x.RSSI), cmp.Compare(x.Addr, y.Addr))
			})
			return near, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

type ble struct {
	b       *Bluetooth
	dev     Device
	char    dbus.ObjectPath
	options map[string]any
	chunk   int
	replies chan []byte
	signals chan *dbus.Signal
	match   []dbus.MatchOption
}

var errNoServices = errors.New("timed out reading the printer's services")

// Connect opens a Bluetooth LE link to the printer at addr.
func (b *Bluetooth) Connect(ctx context.Context, addr string) (Conn, error) {
	is := func(d Device) bool { return strings.EqualFold(d.Addr, addr) }
	var err error
	for attempt := range 3 {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
			}
		}
		// Scanning first makes BlueZ use the LE side of dual-mode printers.
		var near []Device
		if near, err = b.Scan(ctx, 10*time.Second, is); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(near, is)
		if i < 0 {
			return nil, fmt.Errorf("printer %s is not in range: is it on, and not connected to your phone?", addr)
		}
		var c *ble
		if c, err = b.open(ctx, near[i]); err == nil {
			return c, nil
		}
		if errors.Is(err, errNoServices) {
			break // BlueZ picked the classic side; it will again
		}
	}
	return nil, fmt.Errorf("Bluetooth LE: %w", err)
}

func (b *Bluetooth) open(ctx context.Context, dev Device) (_ *ble, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c := &ble{b: b, dev: dev}
	defer func() {
		if err != nil {
			c.Close()
		}
	}()
	if err := b.call(ctx, dev.path, device1+".Connect"); err != nil {
		return nil, err
	}
	var objs objects
	for {
		if objs, err = b.objects(); err != nil {
			return nil, err
		}
		if get[bool](objs[dev.path][device1], "ServicesResolved") {
			break
		}
		select {
		case <-ctx.Done():
			return nil, errNoServices
		case <-time.After(100 * time.Millisecond):
		}
	}

	notify := c.pick(objs)
	if c.char == "" {
		return nil, errors.New("this device has none of the known printer services")
	}
	if notify != "" {
		c.listen(ctx, notify)
	}
	return c, nil
}

// pick chooses the characteristic to write to, and returns the one that
// carries replies, if any.
func (c *ble) pick(objs objects) (notify dbus.ObjectPath) {
	paths := make([]dbus.ObjectPath, 0, len(objs))
	for p := range objs {
		if strings.HasPrefix(string(p), string(c.dev.path)+"/") {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	for _, service := range services {
		best := 0
		for _, p := range paths {
			ch, ok := objs[p][gattChar]
			if !ok {
				continue
			}
			parent := get[dbus.ObjectPath](ch, "Service")
			if get[string](objs[parent][gattServ], "UUID") != service {
				continue
			}
			uuid, flags := get[string](ch, "UUID"), get[[]string](ch, "Flags")
			if slices.Contains(flags, "notify") && (notify == "" || uuid == notifyUUID) {
				notify = p
			}
			command := slices.Contains(flags, "write-without-response")
			if !command && !slices.Contains(flags, "write") {
				continue
			}
			score := 1
			if uuid == writeUUID {
				score = 2
			}
			if score <= best {
				continue
			}
			best, c.char = score, p
			c.options = map[string]any{"type": "request"}
			if command {
				c.options["type"] = "command"
			}
			c.chunk = 20 // the minimum every link supports
			if mtu := get[uint16](ch, "MTU"); mtu > 23 {
				c.chunk = min(128, int(mtu)-3)
			}
		}
		if best > 0 {
			return notify
		}
		notify = ""
	}
	return ""
}

// listen subscribes to replies. Printing works without them, so failure is
// not an error.
func (c *ble) listen(ctx context.Context, notify dbus.ObjectPath) {
	c.match = []dbus.MatchOption{
		dbus.WithMatchSender(bluez),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchPathNamespace(c.dev.path),
	}
	if c.b.bus.AddMatchSignalContext(ctx, c.match...) != nil {
		c.match = nil
		return
	}
	c.replies = make(chan []byte, 64)
	c.signals = make(chan *dbus.Signal, 64)
	c.b.bus.Signal(c.signals)
	go func() {
		dropped := false
		for s := range c.signals {
			if len(s.Body) < 2 || dropped {
				continue
			}
			props, _ := s.Body[1].(map[string]dbus.Variant)
			if v, ok := props["Connected"]; ok && s.Path == c.dev.path && v.Value() == false {
				dropped = true
				close(c.replies)
			} else if v := get[[]byte](props, "Value"); s.Path == notify && len(v) > 0 {
				select {
				case c.replies <- v:
				default: // nobody is reading; status chatter can be dropped
				}
			}
		}
	}()
	_ = c.b.call(ctx, notify, gattChar+".StartNotify")
}

func (c *ble) Write(data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.b.call(ctx, c.char, gattChar+".WriteValue", data, c.options)
}

func (c *ble) Chunk() int             { return c.chunk }
func (c *ble) Replies() <-chan []byte { return c.replies }

func (c *ble) Close() error {
	if c.signals != nil {
		c.b.bus.RemoveSignal(c.signals)
		_ = c.b.bus.RemoveMatchSignal(c.match...)
		close(c.signals)
		c.signals = nil
	}
	if c.dev.connected {
		return nil // it was connected before we came along
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.b.call(ctx, c.dev.path, device1+".Disconnect")
}
