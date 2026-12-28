package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
)

const rm4MiniType uint16 = 0x51da

// RM4-mini framing and sensor fields follow python-broadlink remote.py,
// pinned 730853e5faf2cf979596662faf9def2b1f8fee6d (MIT, see notices).
func (c *serviceClient) rm4Exchange(ctx context.Context, cmd uint32, data []byte) ([]byte, error) {
	if c.devtype != rm4MiniType || c.id == 0 {
		return nil, errors.New("RM4 mini authenticated session required")
	}
	if len(data) > 1024 || (cmd != 0x24 && cmd != 0x02) {
		return nil, errors.New("unsupported RM4 operation")
	}
	if cmd == 0x24 && len(data) != 0 {
		return nil, errors.New("unexpected sensor request payload")
	}
	if cmd == 0x02 {
		if err := validateIR(data); err != nil {
			return nil, err
		}
	}
	req := make([]byte, 6+len(data))
	binary.LittleEndian.PutUint16(req, uint16(4+len(data)))
	binary.LittleEndian.PutUint32(req[2:], cmd)
	copy(req[6:], data)
	r, err := c.exchange(ctx, 0x6a, req)
	if err != nil {
		return nil, err
	}
	n := int(binary.LittleEndian.Uint16(r))
	if n < 4 || n+2 > len(r) || binary.LittleEndian.Uint32(r[2:6]) != cmd {
		return nil, errors.New("invalid RM4 response envelope")
	}
	return r[6 : n+2], nil
}

func (c *serviceClient) rm4Sensors(ctx context.Context) ([]remoteDevice, error) {
	r, err := c.rm4Exchange(ctx, 0x24, nil)
	if err != nil {
		return nil, err
	}
	if len(r) != 4 || int8(r[1]) < -99 || int8(r[1]) > 99 || r[3] > 99 {
		return nil, errors.New("invalid RM4 sensor payload")
	}
	temperature := float64(int8(r[0])) + float64(int8(r[1]))/100
	humidity := float64(r[2]) + float64(r[3])/100
	// A sensor cable is required; no absent-cable or appliance-state inference.
	if temperature < -40 || temperature > 85 || humidity < 0 || humidity > 100 {
		return nil, errors.New("invalid RM4 sensor value")
	}
	return []remoteDevice{{hex.EncodeToString(c.mac), "Broadlink RM4 mini 51DA sensor cable", "ir_gateway_sensor", map[string]any{"temperature_c": temperature, "humidity_pct": humidity}, "", time.Now().UTC()}}, nil
}

// Only conservative, repeat-free IR packet shape is accepted; this checks
// framing, NOT what the particular appliance will do.
func validateIR(code []byte) error {
	if len(code) < 6 || len(code) > 1024 || code[0] != 0x26 || code[1] != 0 {
		return errors.New("only bounded single IR frames supported")
	}
	if int(binary.LittleEndian.Uint16(code[2:4])) != len(code)-4 {
		return errors.New("invalid IR length")
	}
	count := 0
	var total uint64
	for i := 4; i < len(code); {
		p := uint64(code[i])
		i++
		if p == 0 {
			if i+2 > len(code) {
				return errors.New("truncated IR pulse")
			}
			p = uint64(binary.BigEndian.Uint16(code[i : i+2]))
			i += 2
			if p < 256 {
				return errors.New("noncanonical IR pulse")
			}
		}
		total += p
		count++
	}
	if count < 2 || count%2 != 0 || total > 15000 {
		return errors.New("IR pulse count or duration outside supported bound")
	}
	return nil
}

type irProfile struct {
	Address       string            `json:"address"`
	MAC           string            `json:"mac"`
	Appliance     string            `json:"appliance"`
	OwnerApproved bool              `json:"owner_approved"`
	Codes         map[string]string `json:"codes"`
}

var irName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
var benignIRActions = map[string]bool{"tv_power_off": true, "tv_mute": true, "tv_volume_down": true, "display_power_off": true}

// The code catalog belongs to the operator, not a platform voucher or command.
// Deliberately not wired to SDK OnCommand: SDK 1.1.0's callback does not
// establish a trusted, durable owner-authorized execution claim.
// The trusted-dispatch integration must supply one claimed action at a time.
func selectNamedIR(c *serviceClient, name, catalog string) ([]byte, error) {
	if c.devtype != rm4MiniType || !irName.MatchString(name) || !benignIRActions[name] || len(catalog) > 65536 {
		return nil, errors.New("unsupported IR action")
	}
	var profiles []irProfile
	dec := json.NewDecoder(strings.NewReader(catalog))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&profiles); err != nil || len(profiles) > 32 {
		return nil, errors.New("invalid operator IR profiles")
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid trailing operator profile data")
	}
	var out []byte
	matches := 0
	for _, p := range profiles {
		if p.Address != c.address || !strings.EqualFold(p.MAC, hex.EncodeToString(c.mac)) {
			continue
		}
		matches++
		if !p.OwnerApproved || (p.Appliance != "television" && p.Appliance != "display") || len(p.Codes) > 4 || !strings.HasPrefix(name, map[string]string{"television": "tv_", "display": "display_"}[p.Appliance]) {
			return nil, errors.New("IR appliance not authorized")
		}
		raw, ok := p.Codes[name]
		if !ok {
			return nil, errors.New("IR action not provisioned")
		}
		var err error
		out, err = hex.DecodeString(raw)
		if err != nil {
			return nil, errors.New("invalid provisioned IR code")
		}
		if err = validateIR(out); err != nil {
			return nil, err
		}
	}
	if matches != 1 {
		return nil, errors.New("exactly one owner-approved IR profile required")
	}
	return out, nil
}

// The acknowledgement means only that the gateway accepted a transmit
// request. It does not mean the television/display received or obeyed it.
// Never automatically retry on timeout or other indeterminate outcomes.
func sendNamedIR(ctx context.Context, c *serviceClient, name, catalog string) (string, error) {
	if e := ctx.Err(); e != nil {
		return "", e
	}
	code, err := selectNamedIR(c, name, catalog)
	if err != nil {
		return "", err
	}
	if _, err = c.rm4Exchange(ctx, 0x02, code); err != nil {
		return "", fmt.Errorf("IR transmission unconfirmed: %w", err)
	}
	return "gateway accepted IR transmit; appliance state unknown", nil
}
