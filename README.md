# Broadlink Local 1.1.0 （SP3S 与 RM4 mini 温湿度遥测）

此版本保留 SP3S-US (0x9479) / SP3S-EU (0x947A) 已有设备编号、开关状态与瞬时功率 W 采集，新增 RM4 mini 的硬件型号 0x51DA 配原厂温湿度传感器线，采集 temperature_c（°C）、humidity_pct（%）。不支持其它 RM4 型号、红外/射频控制、学习或广播扫描。采用厂商旧 UDP/80 AES-CBC 协议（公共初始密钥，不是强认证）；仅在获得设备所有者授权的隔离私有局域网使用，不暴露公网或共享不可信网络。

## 配置与升级
- 设备接入点：address（明确授权的私有 IPv4）、mac（12位十六进制）、model、local_access_authorized=true。原 SP3S 用户不用新增字段；RM4-mini-51DA 用户须实际安装原厂温湿度传感器线，并确认 rm4_sensor_cable_installed=true。
- 运营方设置 BROADLINK_ALLOWED_IPS 为精确 IP 的逗号分隔列表；两个不同设备用各自授权地址、MAC、型号和独立接入点。
- 下行默认关闭 BROADLINK_ENABLE_SWITCH_CONTROL=false。现有 SP3S 可选 HTTP 回调保留源兼容性，但 SDK 1.1.0 回调自身不验证调用者，正式授权链未获验证，应保持关闭。RM4 不提供任何可调用控制。红外网关发射回执不代表目标电器状态。详见 [授权边界](docs/OWNER-CONTROL-BOUNDARY.md)。
- 设备字段为只读：SP3S on/ power_w；RM4 temperature_c/humidity_pct。详见 [安装、配置、升级与排查指南](docs/RM4-TELEMETRY-1.1.0.md)。

## 镜像、源码与真实验收
镜像精确摘要：ghcr.io/thingspanel/thingspanel-connector-broadlink-local@sha256:11b3190a0d5c06fc7790c905c4a04ce065fbc98fec1871ef7487bccad829fcb0
构建源提交 b9d5629a56485f6e8827e34c68d51ea73efb4648，[双架构 CI](https://github.com/ThingsPanel/thingspanel-connector-broadlink-local/actions/runs/52410249359)通过；原 1.0.0 镜像标签、摘要未改动。此文档与后续验收脚本没有改动镜像运行源。安装依赖运营方正式可信目录，不将 README 或示例目录当签名目录。
- [原版 CE 1.4.10 fresh RM4 / exact SP3S 1.0.0→1.1.0 upgrade](https://github.com/ThingsPanel/thingspanel-connector-broadlink-local/actions/runs/52411095870)：实际 Agent 安装、旧实例ID/配置/绑定/历史保留，新增值正常，独立 RM4 绑定及温湿度历史通过。
- [真实 mixed-site 两独立设备联合验收](https://github.com/ThingsPanel/thingspanel-connector-broadlink-local/actions/runs/52412442964)：双 IP 授权配置在升级前后明确保持；两个不同型号及独立接入点同时绑定、分别历史和新值通过，解绑正常。
- 所有平台运行均 AMD64隔离模拟环境；ARM64镜像构建与摘要检查通过，未验 ARM64运行、实物或 IR/RF控制。源码已验证、资源中心正式发布由维护方审批执行。

协议参考：[MIT Python Broadlink 730853e5](https://github.com/mjg59/python-broadlink/tree/730853e5faf2cf979596662faf9def2b1f8fee6d)。Go 测试：go test -race -count=1 ./...; go vet ./...。许可证及上游声明见 NOTICE 与 licenses/。

示例目录为 ARM64 classic config ID，未签名；AMD64 config ID sha256:96dd7ee64abc36714cb0eec87889511801a63276f490b7f267902c4abb49c7e9；容器仓库的 multiarch index 不是本地镜像ID。正式目录仍由可信维护方生成。
