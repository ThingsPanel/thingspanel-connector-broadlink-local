package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"net"
	"testing"
	"time"
)

func fixture(t *testing.T, bad bool) (*serviceClient, func()) {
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
					state = p[4] == 1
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
			if bad {
				h[0x20] ^= 1
			}
			c.WriteToUDP(h, peer)
			if cmd == 0x65 {
				key = []byte("1234567890abcdef")
			}
		}
	}()
	return d, func() { c.Close() }
}
func TestReadAndControl(t *testing.T) {
	d, close := fixture(t, false)
	defer close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, e := d.devices(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if got[0].Value["on"] != false || got[0].Value["power_w"] != 12.34 {
		t.Fatal(got)
	}
	if e = d.setPower(ctx, true); e != nil {
		t.Fatal(e)
	}
	if e = d.setPower(ctx, false); e != nil {
		t.Fatal(e)
	}
}
func TestInvalidReply(t *testing.T) {
	d, close := fixture(t, true)
	defer close()
	if e := d.auth(context.Background()); e == nil {
		t.Fatal("bad checksum accepted")
	}
}
func TestConfigAndControlGuard(t *testing.T) {
	t.Setenv("BROADLINK_ALLOWED_IPS", "127.0.0.1")
	m := map[string]any{"address": "127.0.0.1", "mac": "aabbccddeeff", "model": "SP3S-EU", "local_access_authorized": true}
	if _, e := newServiceClient(m); e != nil {
		t.Fatal(e)
	}
	delete(m, "local_access_authorized")
	if _, e := newServiceClient(m); e == nil {
		t.Fatal("no consent accepted")
	}
	m["local_access_authorized"] = true
	m["address"] = "1.1.1.1"
	if _, e := newServiceClient(m); e == nil {
		t.Fatal("public accepted")
	}
	h := newHandler(sdk.ConnectorInfo{})
	if _, e := h.OnCommand(context.Background(), sdk.CommandRequest{DeviceID: "absent", Command: map[string]any{"on": true}}); e == nil {
		t.Fatal("unbound command accepted")
	}
	h.bound["d"] = m
	h.tokens["d"] = "test"
	if _, e := h.OnCommand(context.Background(), sdk.CommandRequest{DeviceID: "d", Command: map[string]any{"on": true}}); e == nil {
		t.Fatal("disabled control accepted")
	}
}
