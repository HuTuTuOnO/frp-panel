# Linux Agent 同步远端子网路由

Master 已将可达子网放入下一跳 peer 的 AllowedIPs。Linux Agent 使用这一份配置同步主路由表；只需升级访问端和中转端的 Agent。面板设置、RPC 协议和部署中的 Master 可以沿用现有版本。

## 同步时机

Linux 系统 TUN 和 Linux 内核 WireGuard 后端在接口启动、重建及 peer 配置应用成功后汇总所有 peer 的 AllowedIPs。每轮拉取即使 peer 配置没有变化，也会检查系统路由，补齐缺失项。gVisor 使用隔离网络栈，其他操作系统保留各自的路由行为。

## 路由选择与撤销

- 选择 IPv4 前缀，包括公布的 /32 主机路由。跳过默认路由、与本接口地址段重叠的前缀，以及本节点公布的局域网。
- 目标前缀在主路由表中已有同前缀路由时沿用现状。缺少时通过 netlink 添加指向本 WireGuard 接口的链路路由，并标记为 `proto frppanel`（内核协议号 242）。此号应在该接口上为 Agent 保留。
- 前缀从所有 peer 的 AllowedIPs 中消失后，Agent 仅清理主表中指向该接口且协议号为 242 的对应路由。手工添加的同前缀路由归管理员维护。接口被删除时，Linux 会一起清理指向该接口的路由。

## 验收

Linux Agent 启动系统接口时会在 `/etc/iproute2/rt_protos.d/frppanel.conf` 注册 `242 frppanel`，已有的 242 路由也可使用该名称查询。配置目录只读或该文件存在冲突时，Agent 会记录警告，此时可用数字 242 查询。

例如站点 B 公布 192.168.9.0/24，站点 A 和中转节点均可执行以下只读查询。第一条检查最终出口，第二条只显示 Agent 安装的路由。


```bash
ip -4 route get 192.168.9.1
ip -4 route show table main dev wg0 proto frppanel
```

撤销公布后，再次查询，第二条中应移除该前缀。重新公布后重建接口，路由应自动恢复。下游设备的网关、IP 转发、防火墙和回程仍由站点配置。
