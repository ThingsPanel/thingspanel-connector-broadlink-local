package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"log/slog"
	"net"
	"net/netip"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type remoteDevice struct {
	ID, Name, Type string
	Value          map[string]any
	Unit           string
	UpdatedAt      time.Time
}
type serviceClient struct {
	address string
	mac     []byte
	devtype uint16
	key     []byte
	id      uint32
	count   uint16
	port    int
}

func newServiceClient(cfg map[string]any) (*serviceClient, error) {
	ip, e := netip.ParseAddr(value(cfg, "address"))
	if e != nil || !ip.Is4() || (!ip.IsPrivate() && !ip.IsLoopback()) || ip.IsLinkLocalUnicast() {
		return nil, fmt.Errorf("approved private IPv4 required")
	}
	allowed := false
	for _, x := range strings.Split(getenv("BROADLINK_ALLOWED_IPS"), ",") {
		if strings.TrimSpace(x) == ip.String() {
			allowed = true
		}
	}
	if !allowed {
		return nil, fmt.Errorf("device IP not approved")
	}
	if ok, _ := cfg["local_access_authorized"].(bool); !ok {
		return nil, fmt.Errorf("owner-enabled local access required")
	}
	mac, e := hex.DecodeString(value(cfg, "mac"))
	if e != nil || len(mac) != 6 {
		return nil, fmt.Errorf("invalid MAC")
	}
	models := map[string]uint16{"SP3S-US": 0x9479, "SP3S-EU": 0x947a, "RM4-mini-51DA": rm4MiniType}
	devtype := models[value(cfg, "model")]
	if devtype == rm4MiniType {
		if installed, _ := cfg["rm4_sensor_cable_installed"].(bool); !installed {
			return nil, fmt.Errorf("RM4 mini sensor cable confirmation required")
		}
	}
	if devtype == 0 {
		return nil, fmt.Errorf("unsupported model")
	}
	var count [2]byte
	if _, e = rand.Read(count[:]); e != nil {
		return nil, e
	}
	return &serviceClient{address: ip.String(), mac: mac, devtype: devtype, key: initialKey(), count: binary.LittleEndian.Uint16(count[:]), port: 80}, nil
}
func initialKey() []byte { b, _ := hex.DecodeString("097628343fe99e23765c1513accf8b02"); return b }
func checksum(b []byte) uint16 {
	s := uint16(0xbeaf)
	for _, v := range b {
		s += uint16(v)
	}
	return s
}
func crypt(key, p []byte, enc bool) []byte {
	b, _ := aes.NewCipher(key)
	iv, _ := hex.DecodeString("562e17996d093d28ddb3ba695a2e6f58")
	out := make([]byte, len(p))
	if enc {
		cipher.NewCBCEncrypter(b, iv).CryptBlocks(out, p)
	} else {
		cipher.NewCBCDecrypter(b, iv).CryptBlocks(out, p)
	}
	return out
}
func (c *serviceClient) packet(cmd uint16, p []byte) []byte {
	c.count = (c.count + 1) | 0x8000
	h := make([]byte, 0x38)
	copy(h, []byte{0x5a, 0xa5, 0xaa, 0x55, 0x5a, 0xa5, 0xaa, 0x55})
	binary.LittleEndian.PutUint16(h[0x24:], c.devtype)
	binary.LittleEndian.PutUint16(h[0x26:], cmd)
	binary.LittleEndian.PutUint16(h[0x28:], c.count)
	for i := range c.mac {
		h[0x2a+i] = c.mac[5-i]
	}
	binary.LittleEndian.PutUint32(h[0x30:], c.id)
	binary.LittleEndian.PutUint16(h[0x34:], checksum(p))
	p = append(p, make([]byte, (16-len(p)%16)%16)...)
	h = append(h, crypt(c.key, p, true)...)
	binary.LittleEndian.PutUint16(h[0x20:], checksum(h))
	return h
}
func (c *serviceClient) exchange(ctx context.Context, cmd uint16, p []byte) ([]byte, error) {
	addr := net.JoinHostPort(c.address, strconv.Itoa(c.port))
	d := net.Dialer{Timeout: 3 * time.Second}
	conn, e := d.DialContext(ctx, "udp4", addr)
	if e != nil {
		return nil, fmt.Errorf("device unavailable")
	}
	defer conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	if t, ok := ctx.Deadline(); ok && t.Before(deadline) {
		deadline = t
	}
	conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if _, e = conn.Write(c.packet(cmd, p)); e != nil {
		return nil, fmt.Errorf("device write failed")
	}
	b := make([]byte, 2049)
	n, e := conn.Read(b)
	if e != nil || n < 0x48 || n > 2048 || (n-0x38)%16 != 0 {
		return nil, fmt.Errorf("invalid or missing device reply")
	}
	b = b[:n]
	want := binary.LittleEndian.Uint16(b[0x20:])
	b[0x20] = 0
	b[0x21] = 0
	if checksum(b) != want {
		return nil, fmt.Errorf("invalid response checksum")
	}
	if string(b[:8]) != string([]byte{0x5a, 0xa5, 0xaa, 0x55, 0x5a, 0xa5, 0xaa, 0x55}) || binary.LittleEndian.Uint16(b[0x26:]) != cmd+1 || binary.LittleEndian.Uint16(b[0x28:]) != c.count {
		return nil, fmt.Errorf("mismatched response")
	}
	for i := range c.mac {
		if b[0x2a+i] != c.mac[5-i] {
			return nil, fmt.Errorf("mismatched device MAC")
		}
	}
	if binary.LittleEndian.Uint16(b[0x22:]) != 0 {
		return nil, fmt.Errorf("device declined request")
	}
	if cmd != 0x65 && binary.LittleEndian.Uint32(b[0x30:]) != c.id {
		return nil, fmt.Errorf("mismatched session")
	}
	out := crypt(c.key, b[0x38:], false)
	if checksum(out) != binary.LittleEndian.Uint16(b[0x34:]) {
		return nil, fmt.Errorf("invalid payload checksum")
	}
	return out, nil
}
func (c *serviceClient) auth(ctx context.Context) error {
	b := make([]byte, 0x50)
	for i := 4; i < 20; i++ {
		b[i] = 0x31
	}
	b[0x1e] = 1
	b[0x2d] = 1
	copy(b[0x30:], "Test 1")
	p, e := c.exchange(ctx, 0x65, b)
	if e != nil {
		return e
	}
	if len(p) < 20 {
		return fmt.Errorf("invalid auth reply")
	}
	c.id = binary.LittleEndian.Uint32(p)
	c.key = append([]byte{}, p[4:20]...)
	if c.id == 0 {
		return fmt.Errorf("invalid session")
	}
	return nil
}
func (c *serviceClient) state(ctx context.Context) (bool, error) {
	p := make([]byte, 16)
	p[0] = 1
	r, e := c.exchange(ctx, 0x6a, p)
	if e != nil {
		return false, e
	}
	if r[4] > 1 {
		return false, fmt.Errorf("unexpected switch state")
	}
	return r[4] == 1, nil
}
func (c *serviceClient) devices(ctx context.Context) ([]remoteDevice, error) {
	if e := c.auth(ctx); e != nil {
		return nil, e
	}
	if c.devtype == rm4MiniType {
		return c.rm4Sensors(ctx)
	}
	on, e := c.state(ctx)
	if e != nil {
		return nil, e
	}
	p, e := c.exchange(ctx, 0x6a, []byte{8, 0, 254, 1, 5, 1, 0, 0, 0, 45})
	if e != nil {
		return nil, e
	}
	s := fmt.Sprintf("%02x%02x%02x", p[7], p[6], p[5])
	watts, e := strconv.ParseUint(s, 10, 32)
	if e != nil {
		return nil, fmt.Errorf("invalid BCD power")
	}
	return []remoteDevice{{hex.EncodeToString(c.mac), "Broadlink SP3S", "smart_plug", map[string]any{"on": on, "power_w": float64(watts) / 100}, "", time.Now().UTC()}}, nil
}

type handler struct {
	info              sdk.ConnectorInfo
	mu                sync.RWMutex
	wireMu            sync.Mutex
	bound             map[string]map[string]any // platform device ID -> merged service and device config
	tokens            map[string]string
	clients           map[string]mqtt.Client
	reconcile         chan struct{}
	controlOwner      *blControlOwner
	commandSlots      chan struct{}
	bindingGeneration map[string]uint64
	bindingLife       map[string]context.Context
	cancelBinding     map[string]context.CancelFunc
	generation        uint64
	controlClient     func(map[string]any) (*serviceClient, error)
}

func newHandler(info sdk.ConnectorInfo) *handler {
	return &handler{info: info, controlClient: newServiceClient, bound: map[string]map[string]any{}, tokens: map[string]string{}, clients: map[string]mqtt.Client{}, reconcile: make(chan struct{}, 1), commandSlots: make(chan struct{}, 8), bindingGeneration: map[string]uint64{}, bindingLife: map[string]context.Context{}, cancelBinding: map[string]context.CancelFunc{}}
}

func (h *handler) FormConfig(context.Context) (sdk.FormConfig, error) {
	return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "Broadlink SP3S / RM4 mini 本地接入", "properties": map[string]any{
		"address":                    map[string]any{"type": "string", "title": "授权设备 IPv4"},
		"mac":                        map[string]any{"type": "string", "title": "授权设备 MAC（12位十六进制）"},
		"model":                      map[string]any{"type": "string", "title": "型号", "enum": []string{"SP3S-US", "SP3S-EU", "RM4-mini-51DA"}},
		"rm4_sensor_cable_installed": map[string]any{"type": "boolean", "title": "RM4 mini 已安装温湿度传感线（仅 RM4 必须）"},
		"allow_switch_control":       map[string]any{"type": "boolean", "title": "启用授权普通负载开关控制（默认关闭）"},
		"local_access_authorized":    map[string]any{"type": "boolean", "title": "已由设备所有者启用本地访问"},
	}, "required": []string{"address", "mac", "model", "local_access_authorized"}}}, nil
}

func (h *handler) FormConfigFor(ctx context.Context, req sdk.FormConfigRequest) (sdk.FormConfig, error) {
	if req.FormType == "CFG" {
		return sdk.FormConfig{Schema: map[string]any{
			"type": "object", "title": "模拟云服务设备配置", "properties": map[string]any{},
		}}, nil
	}
	return h.FormConfig(ctx)
}

func (h *handler) RawFormDataFor(_ context.Context, req sdk.FormConfigRequest) (any, bool, error) {
	if req.FormType == "VCRT" {
		return map[string]any{}, true, nil
	}
	return nil, false, nil
}

func (h *handler) ListDevices(ctx context.Context, req sdk.DeviceListRequest) (sdk.DeviceListResponse, error) {
	var cfg map[string]any
	if err := json.Unmarshal([]byte(req.Voucher), &cfg); err != nil {
		return sdk.DeviceListResponse{}, fmt.Errorf("invalid access-point voucher: %w", err)
	}
	c, err := newServiceClient(cfg)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	items, err := c.devices(ctx)
	if err != nil {
		return sdk.DeviceListResponse{}, err
	}
	list := make([]sdk.DiscoveredDevice, 0, len(items))
	for _, d := range items {
		if strings.TrimSpace(d.ID) == "" {
			continue
		}
		externalNumber := deviceNumber(d.ID)
		list = append(list, sdk.DiscoveredDevice{DeviceName: d.Name, DeviceNumber: externalNumber, Description: "Broadlink (" + d.Type + ")", ProtocolConfig: marshal(map[string]any{"remote_id": d.ID, "metric": d.Type, "device_number": externalNumber}), AdditionalInfo: marshal(map[string]any{"unit": d.Unit, "value": d.Value})})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].DeviceNumber < list[j].DeviceNumber })
	page, size := req.Page, req.PageSize
	if page < 1 {
		page = 1
	}
	if size > 100 {
		size = 100
	}
	if page > 10000 {
		return sdk.DeviceListResponse{Total: len(list)}, nil
	}
	if size < 1 {
		size = 10
	}
	start := (page - 1) * size
	end := start + size
	if start > len(list) {
		start = len(list)
	}
	if end > len(list) {
		end = len(list)
	}
	return sdk.DeviceListResponse{Total: len(list), List: list[start:end]}, nil
}

// Called under h.mu. Revoke previous command lifetime before the binding changes.
func (h *handler) renewBinding(id string) {
	if cancel := h.cancelBinding[id]; cancel != nil {
		cancel()
	}
	h.generation++
	h.bindingGeneration[id] = h.generation
	h.bindingLife[id], h.cancelBinding[id] = context.WithCancel(context.Background())
}
func (h *handler) OnDeviceAdd(_ context.Context, req sdk.DeviceAddRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.bindingLife[req.DeviceID] == nil || h.tokens[req.DeviceID] != req.AccessToken || !sameConfig(h.bound[req.DeviceID], req.DeviceConfig) {
		h.renewBinding(req.DeviceID)
		if client := h.clients[req.DeviceID]; client != nil {
			client.Disconnect(250)
		}
		delete(h.clients, req.DeviceID)
	}
	h.bound[req.DeviceID] = clone(req.DeviceConfig)
	h.tokens[req.DeviceID] = req.AccessToken
	return nil
}
func (h *handler) OnConfigUpdate(_ context.Context, req sdk.ConfigUpdateRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !sameConfig(h.bound[req.DeviceID], req.DeviceConfig) {
		h.renewBinding(req.DeviceID)
		if c := h.clients[req.DeviceID]; c != nil {
			c.Disconnect(250)
		}
		delete(h.clients, req.DeviceID)
	}
	h.bound[req.DeviceID] = clone(req.DeviceConfig)
	return nil
}
func (h *handler) OnDeviceDelete(_ context.Context, req sdk.DeviceDeleteRequest) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cancel := h.cancelBinding[req.DeviceID]; cancel != nil {
		cancel()
	}
	delete(h.cancelBinding, req.DeviceID)
	delete(h.bindingLife, req.DeviceID)
	delete(h.bindingGeneration, req.DeviceID)
	delete(h.bound, req.DeviceID)
	delete(h.tokens, req.DeviceID)
	if c := h.clients[req.DeviceID]; c != nil {
		c.Disconnect(250)
	}
	delete(h.clients, req.DeviceID)
	return nil
}
func (h *handler) OnEvent(context.Context, sdk.EventNotification) error {
	select {
	case h.reconcile <- struct{}{}:
	default:
	}
	return nil
}

func value(m map[string]any, k string) string {
	if m == nil {
		return ""
	}
	s, _ := m[k].(string)
	return strings.TrimSpace(s)
}
func marshal(v any) string { b, _ := json.Marshal(v); return string(b) }
func clone(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}
func deviceNumber(id string) string {
	hash := sha256.Sum256([]byte(id))
	return fmt.Sprintf("broadlink-%x", hash[:12])
}
func (h *handler) snapshot() (map[string]map[string]any, map[string]string) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	cfg := map[string]map[string]any{}
	tok := map[string]string{}
	for id, c := range h.bound {
		cfg[id] = clone(c)
		tok[id] = h.tokens[id]
	}
	return cfg, tok
}

func (h *handler) runTelemetry(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			h.mu.Lock()
			for _, cancel := range h.cancelBinding {
				cancel()
			}
			for _, c := range h.clients {
				c.Disconnect(250)
			}
			h.mu.Unlock()
			return
		case <-ticker.C:
			h.publishTelemetry(ctx)
		}
	}
}

func (h *handler) offline(id string, cfg map[string]any, token string) {
	m := h.mqttClient(id, token)
	if m == nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if reflect.DeepEqual(cfg, h.bound[id]) && h.tokens[id] == token {
		m.Publish("devices/status/"+id, 1, false, []byte("0")).WaitTimeout(5 * time.Second)
	}
}
func (h *handler) publishTelemetry(ctx context.Context) {
	if h.info.MQTTBroker == "" {
		return
	}
	configs, tokens := h.snapshot()
	for deviceID, cfg := range configs {
		client, err := newServiceClient(cfg)
		if err != nil {
			h.offline(deviceID, cfg, tokens[deviceID])
			continue
		}
		h.wireMu.Lock()
		devices, err := client.devices(ctx)
		h.wireMu.Unlock()
		if err != nil {
			h.offline(deviceID, cfg, tokens[deviceID])
			continue
		}
		remoteID := value(cfg, "remote_id")
		var found *remoteDevice
		for i := range devices {
			if devices[i].ID == remoteID {
				found = &devices[i]
				break
			}
		}
		if found == nil {
			h.offline(deviceID, cfg, tokens[deviceID])
			continue
		}
		m := h.mqttClient(deviceID, tokens[deviceID])
		if m == nil {
			continue
		}
		h.mu.RLock()
		if !reflect.DeepEqual(cfg, h.bound[deviceID]) || tokens[deviceID] != h.tokens[deviceID] {
			h.mu.RUnlock()
			continue
		}
		payloadMap := clone(found.Value)
		payloadMap["observed_at"] = found.UpdatedAt.UTC().Format(time.RFC3339Nano)
		payload, err := json.Marshal(payloadMap)
		if err != nil {
			h.mu.RUnlock()
			continue
		}
		t := m.Publish("devices/telemetry", 1, false, payload)
		if !t.WaitTimeout(5*time.Second) || t.Error() != nil {
			h.mu.RUnlock()
			continue
		}
		st := m.Publish("devices/status/"+deviceID, 1, false, []byte("1"))
		st.WaitTimeout(5 * time.Second)
		h.mu.RUnlock()
	}
}

func (h *handler) mqttClient(deviceID, token string) mqtt.Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	if token == "" || h.tokens[deviceID] != token {
		return nil
	}
	if client := h.clients[deviceID]; client != nil {
		if client.IsConnected() {
			return client
		}
		client.Disconnect(250)
		delete(h.clients, deviceID)
	}
	opts := mqtt.NewClientOptions().AddBroker(h.info.MQTTBroker).SetClientID("svc-" + deviceID).SetUsername(token).SetConnectTimeout(5 * time.Second).SetAutoReconnect(false)
	if pass, ok := h.bound[deviceID]["_tp_password"].(string); ok && pass != "" {
		opts.SetPassword(pass)
	}
	c := mqtt.NewClient(opts)
	t := c.Connect()
	if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
		return nil
	}
	h.clients[deviceID] = c
	if cfg := h.bound[deviceID]; h.controlOwner.eligible(cfg) && h.controlOwner.authorizedBinding(deviceID, cfg) && blCommandNumber.MatchString(value(cfg, "device_number")) {
		gen := h.bindingGeneration[deviceID]
		topic := "plugin/broadlink-local/devices/command/" + value(cfg, "device_number") + "/+"
		sub := c.Subscribe(topic, 1, func(client mqtt.Client, m mqtt.Message) {
			if m.Retained() || len(m.Payload()) > 4096 {
				return
			}
			select {
			case h.commandSlots <- struct{}{}:
				body, topic := append([]byte(nil), m.Payload()...), m.Topic()
				go func() {
					defer func() { <-h.commandSlots }()
					h.receiveBLCommand(client, deviceID, gen, topic, body, false)
				}()
			default:
			}
		})
		if !sub.WaitTimeout(5*time.Second) || sub.Error() != nil {
			slog.Warn("Broadlink command subscription unavailable; telemetry stays enabled")
		}
	}
	return c
}

// HTTP SDK commands never execute: only the authenticated owner claim path writes.
func (h *handler) OnCommand(_ context.Context, _ sdk.CommandRequest) (sdk.CommandResponse, error) {
	return sdk.CommandResponse{}, fmt.Errorf("managed owner command required")
}
func (c *serviceClient) setPower(ctx context.Context, on bool) error {
	p := make([]byte, 16)
	p[0] = 2
	if on {
		p[4] = 1
	}
	if _, e := c.exchange(ctx, 0x6a, p); e != nil {
		return e
	}
	actual, e := c.state(ctx)
	if e != nil {
		return e
	}
	if actual != on {
		return fmt.Errorf("switch readback mismatch")
	}
	return nil
}
