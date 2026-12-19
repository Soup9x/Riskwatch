package cast

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
)

// Device is a TV the server can cast to: added by an admin (saved) and/or
// found on the network.
type Device struct {
	// ID is the device's address (host:port), stable across scans.
	ID    string `json:"id"`
	Name  string `json:"name"`
	Model string `json:"model,omitempty"`
	Host  string `json:"host"`
	Port  int    `json:"port"`
	// Saved: an admin added it, so it is listed even when a scan misses it.
	Saved bool `json:"saved"`
	// Found: the last network scan saw it.
	Found bool `json:"found"`
}

// Addr is the device's host:port.
func (d Device) Addr() string { return hostPort(d.Host, d.Port) }

// devicesKey is the settings row holding the saved devices (JSON).
const devicesKey = "cast.devices"

// Errors from the directory.
var (
	ErrBadHost   = errors.New("enter the TV's IP address on your network, like 192.168.1.40")
	ErrNoDevice  = errors.New("no such TV")
	ErrUnreached = errors.New("no Chromecast answered at that address (check the IP, and that the TV is on)")
)

// Directory keeps the saved TVs and the last scan's.
type Directory struct {
	DB *sql.DB
	CC *Chromecast
	// Scan finds devices; nil disables discovery (tests).
	Scan func(ctx context.Context) ([]Found, error)
	// Name looks up a device's friendly name; nil skips it.
	Name func(ctx context.Context, host string) (name, model string)
	Now  func() time.Time

	mu      sync.Mutex
	found   []Found
	foundAt time.Time
}

// NewDirectory returns a Directory using mDNS discovery and the devices'
// own name lookup.
func NewDirectory(db *sql.DB) *Directory {
	return &Directory{
		DB:   db,
		CC:   &Chromecast{},
		Scan: func(ctx context.Context) ([]Found, error) { return Discover(ctx, 1500*time.Millisecond) },
		Name: EurekaName,
	}
}

// scanFresh is how long a scan's results are reused.
const scanFresh = time.Minute

func (d *Directory) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Directory) saved(ctx context.Context) ([]Device, error) {
	var raw string
	err := d.DB.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, devicesKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Device
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, nil // a broken value is treated as none
	}
	for i := range out {
		out[i].Saved, out[i].Found = true, false
		out[i].ID = out[i].Addr()
	}
	return out, nil
}

func (d *Directory) save(ctx context.Context, list []Device) error {
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = d.DB.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, devicesKey, string(b), d.now().UTC())
	return err
}

// scan returns the last scan, scanning again when asked or when it is old.
func (d *Directory) scan(ctx context.Context, refresh bool) []Found {
	if d.Scan == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock() // one scan at a time; others wait and reuse it
	if !refresh && !d.foundAt.IsZero() && d.now().Sub(d.foundAt) < scanFresh {
		return d.found
	}
	found, err := d.Scan(ctx)
	if err != nil {
		found = nil
	}
	d.found, d.foundAt = found, d.now()
	return found
}

// List returns the saved TVs and the ones a scan found, saved first.
func (d *Directory) List(ctx context.Context, refresh bool) ([]Device, error) {
	list, err := d.saved(ctx)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	for i, dev := range list {
		at[dev.ID] = i
	}
	var extra []Device
	for _, f := range d.scan(ctx, refresh) {
		dev := Device{Name: f.Name, Model: f.Model, Host: f.Host, Port: f.Port, Found: true}
		dev.ID = dev.Addr()
		if i, ok := at[dev.ID]; ok {
			list[i].Found = true
			if list[i].Model == "" {
				list[i].Model = f.Model
			}
			continue
		}
		extra = append(extra, dev)
	}
	sort.SliceStable(extra, func(i, j int) bool { return strings.ToLower(extra[i].Name) < strings.ToLower(extra[j].Name) })
	return append(list, extra...), nil
}

// Get returns a saved or recently found TV by id. A TV that is neither is
// unknown: the server never casts to an address a user just typed.
func (d *Directory) Get(ctx context.Context, id string) (Device, error) {
	list, err := d.saved(ctx)
	if err != nil {
		return Device{}, err
	}
	for _, dev := range list {
		if dev.ID == id {
			return dev, nil
		}
	}
	d.mu.Lock()
	found := d.found
	d.mu.Unlock()
	for _, f := range found {
		dev := Device{Name: f.Name, Model: f.Model, Host: f.Host, Port: f.Port, Found: true}
		if dev.Addr() == id {
			dev.ID = id
			return dev, nil
		}
	}
	return Device{}, ErrNoDevice
}

// ParseHost reads an address an admin typed: an IP address (v4 or v6),
// optionally with a port. Names aren't accepted: the server would have to
// resolve them, and TVs rarely have one.
func ParseHost(raw string) (string, int, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "http://"), "https://")
	raw = strings.TrimSuffix(raw, "/")
	port := DefaultCastPort
	host := raw
	if ap, err := netip.ParseAddrPort(raw); err == nil {
		host, port = ap.Addr().String(), int(ap.Port())
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil || ip.IsUnspecified() || ip.IsMulticast() || port <= 0 {
		return "", 0, ErrBadHost
	}
	return ip.String(), port, nil
}

// Add checks that a Cast device answers at host:port and saves it. An
// empty name is filled from the device.
func (d *Directory) Add(ctx context.Context, host string, port int, name string) (Device, error) {
	dev := Device{Host: host, Port: port, Name: strings.TrimSpace(name), Saved: true}
	dev.ID = dev.Addr()
	if err := d.CC.Probe(ctx, dev.Addr()); err != nil {
		return Device{}, ErrUnreached
	}
	if d.Name != nil {
		n, model := d.Name(ctx, host)
		if dev.Name == "" {
			dev.Name = n
		}
		dev.Model = model
	}
	if dev.Name == "" {
		for _, f := range d.scan(ctx, false) {
			if hostPort(f.Host, f.Port) == dev.ID {
				dev.Name, dev.Model = f.Name, f.Model
			}
		}
	}
	if dev.Name == "" {
		dev.Name = "TV at " + host
	}
	if len(dev.Name) > 80 {
		dev.Name = dev.Name[:80]
	}
	list, err := d.saved(ctx)
	if err != nil {
		return Device{}, err
	}
	replaced := false
	for i := range list {
		if list[i].ID == dev.ID {
			list[i], replaced = dev, true
		}
	}
	if !replaced {
		if len(list) >= 50 {
			return Device{}, errors.New("too many TVs saved (50)")
		}
		list = append(list, dev)
	}
	return dev, d.save(ctx, list)
}

// Remove forgets a saved TV.
func (d *Directory) Remove(ctx context.Context, id string) error {
	list, err := d.saved(ctx)
	if err != nil {
		return err
	}
	out := list[:0]
	for _, dev := range list {
		if dev.ID != id {
			out = append(out, dev)
		}
	}
	if len(out) == len(list) {
		return ErrNoDevice
	}
	return d.save(ctx, out)
}

// EurekaName asks a Cast device for its name (Google's local setup API on
// port 8008). Best effort: newer firmware may refuse, then it's "".
func EurekaName(ctx context.Context, host string) (string, string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, "8008")+"/setup/eureka_info?params=name,device_info", nil)
	if err != nil {
		return "", ""
	}
	// A LAN address: never through an outbound proxy.
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", ""
	}
	defer func() { _ = resp.Body.Close() }()
	var info struct {
		Name       string `json:"name"`
		DeviceInfo struct {
			ModelName string `json:"model_name"`
		} `json:"device_info"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 64<<10)).Decode(&info) != nil {
		return "", ""
	}
	return info.Name, info.DeviceInfo.ModelName
}
