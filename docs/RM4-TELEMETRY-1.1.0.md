# Broadlink 1.1.0 telemetry release guide
 
- Supported: SP3S-US/EU relay state and instantaneous power W (existing); RM4 mini hardware model 0x51DA paired with original temperature/humidity sensor cable (new). Not an IR/RF control release. No broadlink automatic LAN scan, no unlock or key recovery. Proprietary local legacy AES protocol has a public initial key, not strong authentication. Use only authorized local private network, do not open to public Internet.
- Exact verified image: ghcr.io/thingspanel/thingspanel-connector-broadlink-local@sha256:11b3190a0d5c06fc7790c905c4a04ce065fbc98fec1871ef7487bccad829fcb0, built by run52410249359, original 1.0.0 registry digest unchanged. Resource center publication is performed separately by the maintainer.

## Install and configuration
 
1. Use authorized ThingsPanel platform Plugin Management → Install / upgrade existing Broadlink plugin. Current stock CE 1.4.10 tested, no signed production catalog is provided by this connector; production install depends on the platform operator's trusted catalog and image distribution.
2. Operator sets BROADLINK_ALLOWED_IPS to exact privately addressed devices, comma-separated, not CIDR/range/wildcard. Confirm both devices are owner-authorized and use local UDP 80. The process-level switch-control guard BROADLINK_ENABLE_SWITCH_CONTROL stays false. Do not open HTTP command callbacks to untrusted sources.
3. Existing SP3S binding does not need a new voucher field, preserve installation ID, existing access point and device binding. To add a different RM4 use a separate access-point voucher with its own authorized IP, MAC and model. Set the owner local_access_authorized confirmation, and set rm4_sensor_cable_installed only if the actual original cable is present.
4. SP3S-EU example address 192.168.1.20, model SP3S-EU, MAC 001122334455, local_access_authorized true. RM4 example address 192.168.1.21, model RM4-mini-51DA, MAC 001122334456, local_access_authorized true, rm4_sensor_cable_installed true. These are illustrative values only.
5. Discover and bind separately. Configure respective model telemetry fields read-only: SP3S on (Boolean) / power_w (W); RM4 temperature_c (°C) / humidity_pct (%). Inspect device current and historical values and online status. Do not map temperature/humidity to appliance target state.
 
## Verification and troubleshooting
 
- No discovery: confirm exact allowlist, correct device model/MAC and reachable local UDP 80, owner has enabled local access. RM4 must match model code 0x51DA and supported sensor hardware. An absent cable or a false confirmation is unsupported.
- No samples: inspect platform link status and connector health, confirm access point fields and physical hardware. Synthetic tests are not hardware compatibility guarantees.
- IR/RF control: not supported in this version; internal fixture work is not public command API. Transmitter acknowledgment cannot establish target appliance state. See docs/OWNER-CONTROL-BOUNDARY.md.
- Test evidence: exact published 1.0.0→candidate 1.1.0 stock CE upgrade preserved original installation ID/access voucher/device ID/history and captured new 56.78W value; fresh RM4 exact same candidate actual stock install, discovery/binding/temperature/humidity/history/online/unbind passed. https://github.com/ThingsPanel/thingspanel-connector-broadlink-local/actions/runs/52411095870 .
- - Mixed-site exact update preserved explicit dual allowlist, old SP3S device/installation/voucher/history and new independent RM4 binding; both separate history/fresh samples and unbind passed: https://github.com/ThingsPanel/thingspanel-connector-broadlink-local/actions/runs/52412442964.
- Both architectures built; runtime tests on AMD64 synthetic only; no physical hardware, ARM runtime or IR control acceptance.
 
Protocol reference: https://github.com/mjg59/python-broadlink/tree/730853e5faf2cf979596662faf9def2b1f8fee6d (MIT; separate NOTICE). 
