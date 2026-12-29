package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"net"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func rm4Fixture(t *testing.T, fault string) (*serviceClient, *atomic.Int32, func()) {
	t.Helper()
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	mac, _ := hex.DecodeString("aabbccddeeff")
	client := &serviceClient{address: "127.0.0.1", port: udp.LocalAddr().(*net.UDPAddr).Port, mac: mac, devtype: rm4MiniType, key: initialKey(), count: 0x8001}
	writes := new(atomic.Int32)
	go func() {
		key := initialKey()
		for {
			raw := make([]byte, 2048)
			n, peer, e := udp.ReadFromUDP(raw)
			if e != nil {
				return
			}
			raw = raw[:n]
			cmd := binary.LittleEndian.Uint16(raw[0x26:0x28])
			payload := crypt(key, raw[0x38:], false)
			reply := make([]byte, 32)
			switch cmd {
			case 0x65:
				binary.LittleEndian.PutUint32(reply, 123)
				copy(reply[4:], []byte("1234567890abcdef"))
			case 0x6a:
				op := binary.LittleEndian.Uint32(payload[2:6])
				size := int(binary.LittleEndian.Uint16(payload[:2]))
				if op == 0x24 && size == 4 {
					copy(reply, []byte{8, 0, 0x24, 0, 0, 0, 23, 45, 56, 78})
				} else if op == 2 && size == 10 && bytes.Equal(payload[6:12], []byte{0x26, 0, 2, 0, 10, 20}) {
					writes.Add(1)
					if fault == "drop" {
						continue
					}
					copy(reply, []byte{4, 0, 2, 0, 0, 0})
				} else {
					return
				}
				if fault == "length" {
					reply[0] = 0xff
				}
				if fault == "operation" {
					reply[2] = 0x77
				}
			default:
				return
			}
			h := append([]byte{}, raw[:0x38]...)
			binary.LittleEndian.PutUint16(h[0x26:], cmd+1)
			binary.LittleEndian.PutUint32(h[0x30:], 123)
			binary.LittleEndian.PutUint16(h[0x34:], checksum(reply))
			h[0x20] = 0
			h[0x21] = 0
			h = append(h, crypt(key, reply, true)...)
			binary.LittleEndian.PutUint16(h[0x20:], checksum(h))
			if fault == "checksum" && cmd == 0x6a {
				h[0x20] ^= 1
			}
			_, _ = udp.WriteToUDP(h, peer)
			if cmd == 0x65 {
				key = []byte("1234567890abcdef")
			}
		}
	}()
	return client, writes, func() { udp.Close() }
}

const fixtureCatalog = `[{"address":"127.0.0.1","mac":"aabbccddeeff","appliance":"television","owner_approved":true,"codes":{"tv_volume_down":"260002000a14"}}]`

func TestRM4SensorsAndGatewayAck(t *testing.T) {
	c, w, close := rm4Fixture(t, "")
	defer close()
	d, e := c.devices(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	if len(d) != 1 || d[0].Type != "ir_gateway_sensor" || d[0].Value["temperature_c"] != 23.45 || d[0].Value["humidity_pct"] != 56.78 {
		t.Fatalf("%+v", d)
	}
	if _, ok := d[0].Value["on"]; ok {
		t.Fatal("fabricated appliance state")
	}
	if msg, e := sendNamedIR(context.Background(), c, "tv_volume_down", fixtureCatalog); e != nil || msg != "gateway accepted IR transmit; appliance state unknown" {
		t.Fatalf("%q %v", msg, e)
	}
	if w.Load() != 1 {
		t.Fatal(w.Load())
	}
}
func TestRM4NoRetryOnUnconfirmed(t *testing.T) {
	c, w, close := rm4Fixture(t, "drop")
	defer close()
	if e := c.auth(context.Background()); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, e := sendNamedIR(ctx, c, "tv_volume_down", fixtureCatalog); e == nil {
		t.Fatal("unconfirmed accepted")
	}
	if w.Load() != 1 {
		t.Fatal(w.Load())
	}
}
func TestRM4RejectMalformedReplies(t *testing.T) {
	for _, fault := range []string{"length", "operation", "checksum"} {
		t.Run(fault, func(t *testing.T) {
			c, _, close := rm4Fixture(t, fault)
			defer close()
			if _, e := c.devices(context.Background()); e == nil {
				t.Fatal("malformed accepted")
			}
		})
	}
}
func TestRM4CodeScopeAndGuard(t *testing.T) {
	c, w, close := rm4Fixture(t, "")
	defer close()
	if e := c.auth(context.Background()); e != nil {
		t.Fatal(e)
	}
	tests := []struct{ name, catalog string }{
		{"unlisted", fixtureCatalog},
		{"tv_volume_down", `[{"address":"127.0.0.2","mac":"aabbccddeeff","appliance":"television","owner_approved":true,"codes":{"tv_volume_down":"260002000a14"}}]`},
		{"tv_volume_down", `[{"address":"127.0.0.1","mac":"aabbccddeeff","appliance":"television","owner_approved":false,"codes":{"tv_volume_down":"260002000a14"}}]`},
		{"tv_volume_down", `[{"address":"127.0.0.1","mac":"aabbccddeeff","appliance":"television","owner_approved":true,"codes":{"tv_volume_down":"b20002000a14"}}]`},
		{"tv_volume_down", fixtureCatalog + "{}"},
	}
	for _, v := range tests {
		if _, e := sendNamedIR(context.Background(), c, v.name, v.catalog); e == nil {
			t.Fatal("unauthorized accepted", v)
		}
	}
	for _, s := range []string{"260102000a14", "260004000a14", "26000200000a", "26000300000100", "260001000a", "2600040000ffff01"} {
		b, _ := hex.DecodeString(s)
		if validateIR(b) == nil {
			t.Fatal("invalid code accepted", s)
		}
	}
	if w.Load() != 0 {
		t.Fatal("writes on reject")
	}
	t.Setenv("BROADLINK_ALLOWED_IPS", "127.0.0.1")
	t.Setenv("BROADLINK_ENABLE_SWITCH_CONTROL", "true")
	cfg := map[string]any{"model": "RM4-mini-51DA", "address": "127.0.0.1", "mac": "aabbccddeeff", "remote_id": "aabbccddeeff", "local_access_authorized": true, "allow_switch_control": true}
	if _, e := newServiceClient(cfg); e == nil {
		t.Fatal("cable not affirmed")
	}
	cfg["rm4_sensor_cable_installed"] = true
	if _, e := newServiceClient(cfg); e != nil {
		t.Fatal(e)
	}
	h := newHandler(sdk.ConnectorInfo{})
	h.bound["x"] = cfg
	h.tokens["x"] = "fixture"
	// The SDK callback cannot trigger any RM4 write including switch protocol.
	for _, cmd := range []map[string]any{{"on": true}, {"ir_action": "tv_volume_down"}} {
		if _, e := h.OnCommand(context.Background(), sdk.CommandRequest{DeviceID: "x", Command: cmd}); e == nil {
			t.Fatal("RM4 write dispatched")
		}
	}
}
