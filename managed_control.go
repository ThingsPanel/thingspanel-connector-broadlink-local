package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

var blCommandNumber = regexp.MustCompile(`^[A-Za-z0-9_-]{1,200}$`)
var blCommandID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var blClaimToken = regexp.MustCompile(`^[a-f0-9]{64}$`)

type blControlOwner struct {
	platform *sdk.PlatformClient
	// Exact IPs individually approved by the operator, not tenant-supplied subnets.
	allowed map[string]blApprovedBinding
}

type blApprovedBinding struct {
	ip  netip.Addr
	mac string
}

func newBLControlOwner(platform *sdk.PlatformClient, raw string) (*blControlOwner, error) {
	o := &blControlOwner{platform: platform, allowed: map[string]blApprovedBinding{}}
	seen := map[blApprovedBinding]bool{}
	ips := map[netip.Addr]bool{}
	macs := map[string]bool{}
	for _, entry := range strings.Split(raw, ",") {
		id, address, ok := strings.Cut(strings.TrimSpace(entry), "=")
		host, mac, mok := strings.Cut(address, "/")
		ip, e := netip.ParseAddr(host)
		decoded, de := hex.DecodeString(mac)
		if !ok || !mok || !blCommandID.MatchString(id) || e != nil || !ip.Is4() || (!ip.IsPrivate() && !ip.IsLoopback()) || de != nil || len(decoded) != 6 || hex.EncodeToString(decoded) != mac {
			return nil, errors.New("explicit UUID=private IPv4/lowercase MAC required")
		}
		b := blApprovedBinding{ip, mac}
		if _, exists := o.allowed[id]; exists || seen[b] || ips[ip] || macs[mac] {
			return nil, errors.New("duplicate physical binding")
		}
		seen[b] = true
		ips[ip] = true
		macs[mac] = true
		o.allowed[id] = b
	}
	if platform == nil || len(o.allowed) == 0 || len(o.allowed) > 256 {
		return nil, errors.New("control operator bindings unavailable")
	}
	return o, nil
}
func (o *blControlOwner) eligible(cfg map[string]any) bool {
	if o == nil || value(cfg, "metric") != "smart_plug" || (value(cfg, "model") != "SP3S-US" && value(cfg, "model") != "SP3S-EU") {
		return false
	}
	allow, _ := cfg["allow_switch_control"].(bool)
	local, _ := cfg["local_access_authorized"].(bool)
	return allow && local && value(cfg, "mac") == value(cfg, "remote_id")
}
func (o *blControlOwner) authorizedBinding(id string, cfg map[string]any) bool {
	if o == nil {
		return false
	}
	ip, e := netip.ParseAddr(value(cfg, "address"))
	b, ok := o.allowed[id]
	return e == nil && ok && b == (blApprovedBinding{ip, value(cfg, "mac")})
}

type blOwnerRequest struct {
	CommandID  string `json:"command_id"`
	DeviceID   string `json:"device_id"`
	WireSHA256 string `json:"wire_sha256"`
	ClaimToken string `json:"claim_token,omitempty"`
	Result     string `json:"result,omitempty"`
}
type blOwnerResponse struct {
	State      string `json:"state"`
	ClaimToken string `json:"claim_token,omitempty"`
	ExpiresAt  int64  `json:"expires_at,omitempty"`
}

func (o *blControlOwner) call(ctx context.Context, op string, req blOwnerRequest) (blOwnerResponse, error) {
	var out blOwnerResponse
	raw, e := o.platform.Post(ctx, "/api/v1/plugin/commands/"+op, req)
	if e != nil {
		return out, e
	}
	if json.Unmarshal(raw, &out) != nil || out.State == "" {
		return out, errors.New("invalid command owner response")
	}
	return out, nil
}
func blTypedCommand(obj map[string]any) (bool, error) {
	method, ok := obj["method"].(string)
	params, pok := obj["params"].(map[string]any)
	if !ok || !pok || method != "set_power" || len(obj) != 2 || len(params) != 1 {
		return false, errors.New("invalid command")
	}
	on, vok := params["on"].(bool)
	if !vok {
		return false, errors.New("invalid switch state")
	}
	return on, nil
}
func blBindingConfig(access, dev map[string]any) map[string]any {
	cfg := clone(parseMap(access["voucher"]))
	protocol := parseMap(dev["protocol_config"])
	cfg["_tp_scope"] = marshal([]any{access["tenant_id"], access["id"]})
	cfg["remote_id"] = value(protocol, "remote_id")
	cfg["metric"] = value(protocol, "metric")
	delete(cfg, "device_number")
	if n := value(dev, "device_number"); n != "" {
		cfg["device_number"] = n
	}
	cfg["_tp_password"], _ = parseMap(dev["voucher"])["password"].(string)
	return cfg
}

func (o *blControlOwner) fresh(ctx context.Context, id, token string, cfg map[string]any) bool {
	raw, e := o.platform.ServiceAccessList(ctx)
	if e != nil {
		return false
	}
	var rows []map[string]any
	if json.Unmarshal(raw, &rows) != nil {
		return false
	}
	matches := 0
	for _, a := range rows {
		devices, _ := a["devices"].([]any)
		for _, v := range devices {
			d, ok := v.(map[string]any)
			if !ok || value(d, "id") != id {
				continue
			}
			currentToken, _ := parseMap(d["voucher"])["username"].(string)
			if currentToken == token && sameConfig(blBindingConfig(a, d), cfg) {
				matches++
			}
		}
	}
	return matches == 1
}
func (h *handler) receiveBLCommand(client mqtt.Client, id string, gen uint64, topic string, body []byte, retained bool) {
	if retained || h.controlOwner == nil {
		return
	}
	h.mu.RLock()
	cfg, token, life := clone(h.bound[id]), h.tokens[id], h.bindingLife[id]
	current := h.clients[id] == client && h.bindingGeneration[id] == gen && life != nil && life.Err() == nil
	h.mu.RUnlock()
	if !current {
		return
	}
	if !h.controlOwner.eligible(cfg) || !h.controlOwner.authorizedBinding(id, cfg) {
		return
	}
	number := value(cfg, "device_number")
	prefix := "plugin/broadlink-local/devices/command/" + number + "/"
	if !blCommandNumber.MatchString(number) || !strings.HasPrefix(topic, prefix) {
		return
	}
	cmdID := strings.TrimPrefix(topic, prefix)
	if !blCommandID.MatchString(cmdID) {
		return
	}
	obj, e := parseWireCommand(body)
	if e != nil {
		return
	}
	action, e := blTypedCommand(obj)
	if e != nil {
		return
	}
	ctx, cancel := context.WithTimeout(life, 15*time.Second)
	defer cancel()
	stillCurrent := func() bool {
		h.mu.RLock()
		defer h.mu.RUnlock()
		return h.bindingGeneration[id] == gen && h.clients[id] == client && h.tokens[id] == token && sameConfig(h.bound[id], cfg) && life.Err() == nil
	}
	if !stillCurrent() || !h.controlOwner.fresh(ctx, id, token, cfg) || !stillCurrent() {
		return
	}
	sum := sha256.Sum256(body)
	req := blOwnerRequest{CommandID: cmdID, DeviceID: id, WireSHA256: hex.EncodeToString(sum[:])}
	claim, e := h.controlOwner.call(ctx, "claim", req)
	if e != nil {
		return
	}
	result := -1
	switch claim.State {
	case "verified":
		if claim.ClaimToken == "" {
			result = 0
		}
	case "failed", "uncertain":
		if claim.ClaimToken == "" {
			result = 1
		}
	case "execute":
		expiry := time.UnixMilli(claim.ExpiresAt)
		if !blClaimToken.MatchString(claim.ClaimToken) || !expiry.After(time.Now()) || expiry.After(time.Now().Add(24*time.Hour)) {
			return
		}
		run, stop := context.WithDeadline(ctx, expiry)
		e := h.executeSwitch(run, cfg, action, func(ctx context.Context) bool {
			return stillCurrent() && h.controlOwner.fresh(ctx, id, token, cfg) && stillCurrent()
		})
		verified := e == nil && stillCurrent() && run.Err() == nil
		stop()
		req.Result = "uncertain"
		if verified {
			req.Result = "verified"
		}
		req.ClaimToken = claim.ClaimToken
		done, e := h.controlOwner.call(ctx, "complete", req)
		if e == nil && done.State == req.Result && done.ClaimToken == "" {
			result = 1
			if verified {
				result = 0
			}
		}
	}
	if result < 0 || !stillCurrent() || ctx.Err() != nil || !client.IsConnected() {
		return
	}
	// Serialize the final binding check with callbacks. Scope the standard ACK to this device connection.
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.bindingGeneration[id] != gen || h.clients[id] != client || life.Err() != nil {
		return
	}
	t := client.Publish("devices/command/response/"+cmdID, 1, false, []byte(fmt.Sprintf(`{"result":%d}`, result)))
	t.WaitTimeout(3 * time.Second)
}

func (h *handler) executeSwitch(ctx context.Context, cfg map[string]any, on bool, authorize func(context.Context) bool) error {
	if ctx.Err() != nil || authorize == nil || !authorize(ctx) {
		return errors.New("control scope changed")
	}
	c, e := h.controlClient(cfg)
	if e != nil {
		return e
	}
	if c.devtype == rm4MiniType || hex.EncodeToString(c.mac) != value(cfg, "remote_id") {
		return errors.New("not supported switch identity")
	}
	// All wire exchanges are serialized with telemetry; authentication itself is read-only.
	h.wireMu.Lock()
	defer h.wireMu.Unlock()
	if ctx.Err() != nil || !authorize(ctx) {
		return errors.New("binding revoked before authentication")
	}
	if e = c.auth(ctx); e != nil {
		return e
	}
	if ctx.Err() != nil || !authorize(ctx) {
		return errors.New("binding revoked before write")
	}
	return c.setPower(ctx, on)
}
