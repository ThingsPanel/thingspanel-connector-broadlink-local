package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

type blTestClient struct {
	mqtt.Client
	mu   sync.Mutex
	acks []string
}

func (c *blTestClient) IsConnected() bool { return true }
func (c *blTestClient) Publish(topic string, qos byte, retained bool, payload interface{}) mqtt.Token {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.acks = append(c.acks, topic+" "+string(payload.([]byte)))
	return &blTestToken{}
}
func (c *blTestClient) Disconnect(uint) {}

type blTestToken struct{}

func (*blTestToken) Wait() bool                     { return true }
func (*blTestToken) WaitTimeout(time.Duration) bool { return true }
func (*blTestToken) Done() <-chan struct{}          { c := make(chan struct{}); close(c); return c }
func (*blTestToken) Error() error                   { return nil }
func ownerSwitchFixture(t *testing.T, freeze *atomic.Bool, packets, writes *atomic.Int32) (*serviceClient, func()) {
	t.Helper()
	c, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if e != nil {
		t.Fatal(e)
	}
	mac, _ := hex.DecodeString("aabbccddeeff")
	d := &serviceClient{address: "127.0.0.1", port: c.LocalAddr().(*net.UDPAddr).Port, mac: mac, key: initialKey(), devtype: 0x947a, count: 0xf022}
	go func() {
		state := false
		key := initialKey()
		session := uint32(0x1234)
		for {
			buf := make([]byte, 2048)
			n, peer, e := c.ReadFromUDP(buf)
			if e != nil {
				return
			}
			if n < 72 {
				return
			}
			buf = buf[:n]
			cmd := binary.LittleEndian.Uint16(buf[0x26:])
			packets.Add(1)
			if cmd == 0x65 {
				key = initialKey()
			}
			p := crypt(key, buf[0x38:], false)
			out := make([]byte, 32)
			if cmd == 0x65 {
				binary.LittleEndian.PutUint32(out, session)
				copy(out[4:], []byte("1234567890abcdef"))
			} else {
				switch p[0] {
				case 1:
					if state {
						out[4] = 1
					}
				case 2:
					writes.Add(1)
					if !freeze.Load() {
						state = p[4] == 1
					}
				case 8:
					out[5] = 0x34
					out[6] = 0x12
					out[7] = 0
				default:
					return
				}
			}
			// fixture response generated independently from request header.
			h := append([]byte{}, buf[:0x38]...)
			binary.LittleEndian.PutUint16(h[0x26:], cmd+1)
			binary.LittleEndian.PutUint32(h[0x30:], session)
			binary.LittleEndian.PutUint16(h[0x34:], checksum(out))
			h[0x20] = 0
			h[0x21] = 0
			h = append(h, crypt(key, out, true)...)
			binary.LittleEndian.PutUint16(h[0x20:], checksum(h))

			c.WriteToUDP(h, peer)
			if cmd == 0x65 {
				key = []byte("1234567890abcdef")
			}
		}
	}()
	return d, func() { c.Close() }
}
func TestManagedSwitchOwnerGate(t *testing.T) {
	const id = "11111111-1111-4111-8111-111111111111"
	const number = "svc-lab-switch"
	const body = `{"method":"set_power","params":{"on":true}}`
	const cmd1 = "22222222-2222-4222-8222-222222222222"
	const cmd2 = "33333333-3333-4333-8333-333333333333"
	const cmd3 = "44444444-4444-4444-8444-444444444444"
	const cmd4 = "55555555-5555-4555-8555-555555555555"
	const falseBody = `{"method":"set_power","params":{"on":false}}`
	cfg := map[string]any{"address": "127.0.0.1", "mac": "aabbccddeeff", "model": "SP3S-EU", "local_access_authorized": true, "allow_switch_control": true}
	dev := map[string]any{"id": id, "device_number": number, "voucher": map[string]any{"username": "fixture", "password": "test"}, "protocol_config": map[string]any{"remote_id": "aabbccddeeff", "metric": "smart_plug"}}
	access := map[string]any{"id": "access", "tenant_id": "tenant", "voucher": cfg, "devices": []any{dev}}
	var available, fresh atomic.Bool
	fresh.Store(true)
	available.Store(true)
	var claimsMu sync.Mutex
	claims := map[string]string{}
	sum := sha256.Sum256([]byte(body))
	offSum := sha256.Sum256([]byte(falseBody))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-runtime" {
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/api/v1/plugin/service/access/list" {
			var rows []any
			if fresh.Load() {
				rows = []any{access}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": rows})
			return
		}
		if !available.Load() {
			w.WriteHeader(404)
			return
		}
		var req blOwnerRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.DeviceID != id || (req.WireSHA256 != hex.EncodeToString(sum[:]) && req.WireSHA256 != hex.EncodeToString(offSum[:])) {
			w.WriteHeader(403)
			return
		}
		claimsMu.Lock()
		defer claimsMu.Unlock()
		resp := blOwnerResponse{}
		switch r.URL.Path {
		case "/api/v1/plugin/commands/claim":
			if req.CommandID == cmd3 {
				w.WriteHeader(403)
				return
			}
			resp.State = claims[req.CommandID]
			if resp.State == "" {
				claims[req.CommandID] = "claimed"
				resp.State = "execute"
				resp.ClaimToken = strings.Repeat("a", 64)
				resp.ExpiresAt = time.Now().Add(30 * time.Second).UnixMilli()
			}
		case "/api/v1/plugin/commands/complete":
			if claims[req.CommandID] != "claimed" || req.ClaimToken != strings.Repeat("a", 64) {
				w.WriteHeader(403)
				return
			}
			claims[req.CommandID] = req.Result
			resp.State = req.Result
		default:
			w.WriteHeader(404)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": resp})
	}))
	defer server.Close()
	platform := sdk.NewPlatformClient(sdk.ConnectorInfo{BackendURL: server.URL, RuntimeToken: "fixture-runtime", ServiceIdentifier: "broadlink-local"}, nil)
	owner, e := newBLControlOwner(platform, id+"=127.0.0.1/aabbccddeeff")
	if e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{id + "=8.8.8.8/1", id + "=127.0.0.1/0", id + "=127.0.0.1/aabbccddeeff," + cmd2 + "=127.0.0.1/aabbccddeeff"} {
		if _, e := newBLControlOwner(platform, raw); e == nil {
			t.Fatal("invalid operator scope accepted")
		}
	}
	h := newHandler(sdk.ConnectorInfo{})
	h.controlOwner = owner
	// Actual UDP protocol; MQTT and owner HTTP fixtures are not the production broker.
	var freeze atomic.Bool
	var packets, writes atomic.Int32
	d, close := ownerSwitchFixture(t, &freeze, &packets, &writes)
	defer close()
	h.controlClient = func(cfg map[string]any) (*serviceClient, error) {
		c := *d
		c.key = initialKey()
		c.id = 0
		return &c, nil
	}
	if e = h.OnDeviceAdd(context.Background(), sdk.DeviceAddRequest{DeviceID: id, DeviceConfig: blBindingConfig(access, dev), AccessToken: "fixture"}); e != nil {
		t.Fatal(e)
	}
	client := &blTestClient{}
	h.clients[id] = client
	generation := h.bindingGeneration[id]
	send := func(command, raw string, retained bool) {
		h.receiveBLCommand(client, id, generation, "plugin/broadlink-local/devices/command/"+number+"/"+command, []byte(raw), retained)
	}
	available.Store(false)
	send(cmd1, body, false)
	if packets.Load() != 0 || len(client.acks) != 0 {
		t.Fatal("old platform wrote or ACKed")
	}
	available.Store(true)
	fresh.Store(false)
	send(cmd1, body, false)
	if packets.Load() != 0 || len(client.acks) != 0 {
		t.Fatal("stale scope wrote")
	}
	fresh.Store(true)
	send(cmd3, body, false)
	send(cmd1, body, true)
	send(cmd1, `{"method":"set_power","params":{"on":true,"on":false}}`, false)
	if packets.Load() != 0 || len(client.acks) != 0 {
		t.Fatal("denied or malformed delivery wrote")
	}
	send(cmd1, body, false)
	send(cmd1, body, false)
	if writes.Load() != 1 || len(client.acks) != 2 || !strings.HasSuffix(client.acks[0], `{"result":0}`) {
		t.Fatalf("unexpected physical writes=%d ACK=%v", writes.Load(), client.acks)
	}
	freeze.Store(true)
	send(cmd4, falseBody, false)
	send(cmd4, falseBody, false)
	if writes.Load() != 2 || len(client.acks) != 4 || !strings.HasSuffix(client.acks[2], `{"result":1}`) || !strings.HasSuffix(client.acks[3], `{"result":1}`) {
		t.Fatalf("false success or unsafe retry writes=%d acks=%v", writes.Load(), client.acks)
	}
	if _, e = h.OnCommand(context.Background(), sdk.CommandRequest{DeviceID: id, Command: map[string]any{"on": false}}); e == nil {
		t.Fatal("HTTP bypass accepted")
	}
	changed := blBindingConfig(access, dev)
	changed["address"] = "127.0.0.2"
	if e = h.OnConfigUpdate(context.Background(), sdk.ConfigUpdateRequest{DeviceID: id, DeviceConfig: changed}); e != nil {
		t.Fatal(e)
	}
	send(cmd2, body, false)
	if writes.Load() != 2 || len(client.acks) != 4 {
		t.Fatal("old binding wrote")
	}
}
