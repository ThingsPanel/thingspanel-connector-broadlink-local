# Broadlink SP3S Local（1.0.0）
专用于经过设备所有者授权、启用本地访问的 SP3S-US (0x9479) / SP3S-EU (0x947A) 智能插座。Go 原生 UDP 80，按 MIT Python Broadlink 730853e5faf2cf979596662faf9def2b1f8fee6d 的开源协议事实实现握手、开关状态和瞬时功率 W；不把 W 误作 kWh。非全系列设备。网络仅私有数字 IPv4；由运营设置 BROADLINK_ALLOWED_IPS 精确目标；凭证只填写被授权设备 MAC、型号、IP 和 owner-enabled 布尔确认。采用厂商旧协议的公共初始 AES-CBC 密钥而非强认证；拒绝锁定设备错误，无解锁、广播扫描、默认绕过、IR/RF 操作；不应暴露公网或多租户共享网络。设备实物未验；1.0.0 已正式上架。

控制仅限明确启用 allow_switch_control 后，向已绑定设备发出 ThingsPanel HTTP command {"on":true/false}，发出写操作后读取状态核验才报告成功。不支持任意报文或危险负载；默认关闭控制，勿用于医疗、生命安全、安防、能源调度等关键设备。普通负载现场由操作方核对安全。

下行默认在进程级也关闭（BROADLINK_ENABLE_SWITCH_CONTROL=false），运营需同时开启此开关及接入点的 allow_switch_control。SDK v1.1.0 HTTP command 回调本身未校验来访身份，因此必须由部署方使用仅后端可达的私有网络和经过验证的平台 ACL/认证网关，生产验收前不得开启控制；没有真实平台验证不能承诺命令路由或多租户安全。

## 协议及平台映射
- 设备 ID：已知 MAC 12 hex；发现外部编号为稳定 SHA256 前缀。
- 遥测 on：SP3S check_power 0x6A/01 的状态字节；power_w：SP3S get_energy BCD 0x6A/08 返回字节 7,6,5 逆序 /100，单位 W。
- 下行 on：0x6A/02 布尔值 0/1，随后独立状态读取验证；收到协议错误、超时、读回不匹配时失败，无自动写重试。
- 上游来源：https://github.com/mjg59/python-broadlink/tree/730853e5faf2cf979596662faf9def2b1f8fee6d （device.py、switch.py、__init__.py）。本地模拟不代表真机抓包；额外响应头严格校验可能需真机兼容性复验。
- 运行 tests: go test -buildvcs=false -v ./...；go vet -buildvcs=false ./...。部署需按 Kit publish-and-install 生成真实双架构镜像并签名，example catalog 的空摘要不可发布。

## Published 1.0.0 acceptance
[Stock ThingsPanel CE 1.4.10 acceptance, run 52307594751](https://github.com/ThingsPanel/thingspanel-connector-broadlink-local/actions/runs/52307594751): exact published OCI image on Linux/amd64, official unmodified Agent with an isolated test-signed catalog, binding, actual tenant API current/history/online, unbind. Synthetic device/broker only; no physical-device testing or command operation in this acceptance. The arm64 image was built/verified, not run here. Existing version and registry digest unchanged.
