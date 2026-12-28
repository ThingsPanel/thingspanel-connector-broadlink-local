# Broadlink Local（1.1.0 候选；SP3S 已有公开版 1.0.0）
专用于经过设备所有者授权、启用本地访问的 SP3S-US (0x9479) / SP3S-EU (0x947A) 智能插座。Go 原生 UDP 80，按 MIT Python Broadlink 730853e5faf2cf979596662faf9def2b1f8fee6d 的开源协议事实实现握手、开关状态和瞬时功率 W；不把 W 误作 kWh。非全系列设备。网络仅私有数字 IPv4；由运营设置 BROADLINK_ALLOWED_IPS 精确目标；凭证只填写被授权设备 MAC、型号、IP 和 owner-enabled 布尔确认。采用厂商旧协议的公共初始 AES-CBC 密钥而非强认证；拒绝锁定设备错误，无解锁、广播扫描、默认绕过、公开旧版 IR/RF 操作；不应暴露公网或多租户共享网络。1.0.0 已通过原版 CE 模拟安装测试；新增 RM4 候选的真正硬件、CE 平台及镜像运行未验。候选提交材料不等于已发布。

控制仅限明确启用 allow_switch_control 后，向已绑定设备发出 ThingsPanel HTTP command {"on":true/false}，发出写操作后读取状态核验才报告成功。不支持任意报文或危险负载；默认关闭控制，勿用于医疗、生命安全、安防、能源调度等关键设备。普通负载现场由操作方核对安全。

下行默认在进程级也关闭（BROADLINK_ENABLE_SWITCH_CONTROL=false），运营需同时开启此开关及接入点的 allow_switch_control。SDK v1.1.0 HTTP command 回调本身未校验来访身份，因此必须由部署方使用仅后端可达的私有网络和经过验证的平台 ACL/认证网关，生产验收前不得开启控制；没有真实平台验证不能承诺命令路由或多租户安全。

## 协议及平台映射
- 设备 ID：已知 MAC 12 hex；发现外部编号为稳定 SHA256 前缀。
- 遥测 on：SP3S check_power 0x6A/01 的状态字节；power_w：SP3S get_energy BCD 0x6A/08 返回字节 7,6,5 逆序 /100，单位 W。
- 下行 on：0x6A/02 布尔值 0/1，随后独立状态读取验证；收到协议错误、超时、读回不匹配时失败，无自动写重试。
- 上游来源：https://github.com/mjg59/python-broadlink/tree/730853e5faf2cf979596662faf9def2b1f8fee6d （device.py、switch.py、remote.py、__init__.py）。本地模拟不代表真机抓包；额外响应头严格校验可能需真机兼容性复验。
- 运行 tests: go test -buildvcs=false -v ./...；go vet -buildvcs=false ./...。部署需按 Kit publish-and-install 生成真实双架构镜像并签名，example catalog 的空摘要不可发布。

## 1.1.0 候选：RM4 mini (仅 0x51DA)
- 现有 SP3S-US/EU 行为不变，已绑定旧 ID 不变。填同样接入字段，型号选 RM4-mini-51DA，必须配装原厂温湿度传感器线，且勾选 rm4_sensor_cable_installed（传感器缺失、虚假确认不保证有数据）。
- 新温湿度字段 temperature_c / humidity_pct，分别 °C / %。只报告网关传感器数据，不代表红外目标状态；其他型号、RF、学习、解锁均不支持。
- IR 实现只接受运行运营方事先核对并配置的普通电视/显示屏命名红外指令（明确关闭、静音、调低音量；操作者负责逐台确认不是 toggle 或其他设备指令）。名称不证明信号语义；IR 编码不能授权未知目标。只允许单次有长度验证的 0x26 红外帧，无重复/射频。候选下行的内部函数已实现，但**没有注册到 SDK HTTP command 回调，也没有运行开关**，无法从 ThingsPanel 操作；等正式底座提供实际验证的 owner claim、绑定代次、重试防护/授权契约后再接入。既不可用 HTTP 回调绕过，也不可声称红外发射即电器状态。无广播发现，无第三方代码库抓取遥控码，无实体设备动作。
- 内部候选测试的操作员配置示例结构（示例不提供真实控制码）：`[{"address":"192.168.1.10","mac":"001122334455","appliance":"television","owner_approved":true,"codes":{"tv_power_off":"<owner verified IR hex>"}}]`。必须分别确认合法本地地址与真实所有者授权。生产启用前需平台真正命令授权闭环及实机 IR 验收。
