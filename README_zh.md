# tiny-frpc

[English](README.md) | 中文

# 简介

frp 在 >= v0.53.0 版本已经支持 ssh tunnel 模式 [ssh tunnel gateway](https://github.com/fatedier/frp?tab=readme-ov-file#ssh-tunnel-gateway)。 用户可以通过标准的 ssh 协议来跟 frps 进行通信，完成反向代理。该模式可以不依赖于 frpc 二进制。

很多用户需要在一些低配计算机或嵌入式设备里使用反向代理，这些机器内存和存储空间有限，可能无法正常使用原版的 frpc。本项目旨在提供最简版本的反向代理，只通过 ssh 协议与 frps 完成反向代理。

我们提供了2种二进制程序，native ssh 的版本(tiny-frpc-ssh)和 standalone 版本(tiny-frpc)。2种程序都是解析 frpc toml 文件(conf/frpc_full_example.toml)，与 frps 通信完成反向代理。

* native ssh 版本需要你本机已经有 ssh 程序，否则无法使用。 该二进制文件较小。

* standalone 版本不依赖本机的 ssh 程序，优先读取 `~/.ssh/` 下的密钥（`id_rsa`、`id_ed25519`、`id_ecdsa`），找不到时自动在内存中生成临时 `ed25519` 密钥，适合嵌入式或只读文件系统开箱即用。两个版本均内置断线指数退避重连与 SSH keepalive。


# 使用

## 1. 下载 tiny-frpc
用户自己决定是用 native ssh 版本还是 standalone 版本。请移步到本项目的 [releases](https://github.com/gofrp/tiny-frpc/releases) 下载。


## 2. 准备 frpc toml 文件
注意：本项目只支持 toml 文件格式，仅支持 `token` 鉴权（SSH 隧道模式不支持 `oidc`、`visitors`、`requestHeaders`、`routeByHTTPUser`，`clientID` 仅支持单代理配置，支持代理级 `metadatas`），且代理名、用户名、token 等参数值不能包含空白字符。
压缩包解压之后，里面有最简使用配置，完整配置参考本项目 conf/frpc_full_example.toml

举个例子：

frps 的最简配置：
```
# frps.toml

bindPort = 7000

vhostHTTPPort = 80

sshTunnelGateway.bindPort = 2200
```

tiny-frpc 的配置：
```
# frpc.toml

serverAddr = "x.x.x.x"

# frps ssh tunnel gateway port
serverPort = 2200

[[proxies]]
name = "test-tcp-server"
type = "tcp"
localIP = "127.0.0.1"
localPort = 5000
remotePort = 6000

[[proxies]]
name = "test-http-web"
type = "http"
localIP = "127.0.0.1"
localPort = 7080
customDomains = ["test-tiny-frpc.frps.com"]
locations = ["/", "/pic"]
```

## 3. 运行
> ./tiny-frpc -c frpc.toml

or

> ./tiny-frpc-ssh -c frpc.toml

可选开启 SSH 服务端 HostKey 校验（防中间人攻击）：

> ./tiny-frpc -c frpc.toml -ssh-host-key-fingerprint SHA256:<fingerprint>

or

> ./tiny-frpc -c frpc.toml -ssh-known-hosts /path/to/known_hosts
> ./tiny-frpc-ssh -c frpc.toml -ssh-known-hosts /path/to/known_hosts

TCP 服务：

> nc -zv x.x.x.x 6000

or

> telnet x.x.x.x 6000

可以测试内网端口是否已经成功代理到公网。如果通了，可以在公网访问 TCP 服务了。

HTTP 服务：

假设 test-tiny-frpc.frps.com 域名解析到 frps 所在的机器，则可以通过

> curl -v 'http://test-tiny-frpc.frps.com/'

访问到内网的 HTTP 服务。

## 4. 后台常驻运行

### systemd（Linux）

```ini
[Unit]
Description=tiny-frpc reverse proxy
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/tiny-frpc -c /etc/tiny-frpc/frpc.toml
Restart=on-failure
RestartSec=5s

[Install]
WantedBy=multi-user.target
```

### OpenWrt（procd）

保存为 `/etc/init.d/tiny-frpc`（执行 `chmod +x /etc/init.d/tiny-frpc && /etc/init.d/tiny-frpc enable && /etc/init.d/tiny-frpc start`）：

```sh
#!/bin/sh /etc/rc.common
START=95
STOP=10
USE_PROCD=1

start_service() {
    procd_open_instance
    procd_set_param command /usr/bin/tiny-frpc -c /etc/tiny-frpc/frpc.toml
    procd_set_param respawn
    procd_set_param stdout 1
    procd_set_param stderr 1
    procd_close_instance
}
```


# 原理
![how tiny frpc works](doc/pic/architecture.png)

# 贡献

我们欢迎对 tiny-frpc 项目的贡献。如果您有兴趣帮助，请在我们的 [CONTRIBUTING.md](CONTRIBUTING.md) 文件中找到贡献指南。我们期待您的Pull Requests 和 Issue 报告。

# FAQ
## 跟 frp 什么关系？
不是跟 frp 一样的项目，不是为了取代 frp，是 frp 的一个 side project。frp 包含 frpc 和 frps 客户端和服务端，tiny-frpc 只是 frpc 的一个 slim 版本。

## 跟 frpc 什么关系？
tiny-frpc 是 frpc 的一个 slim 版本，功能是 frpc 的子集，提供最精简的反向代理能力，底层走的是 SSH 协议与 frps 通信。

## 适用场景
对资源敏感型的设备，如微型嵌入式设备。

frpc file size < 15MB

tiny-frpc size < 7MB

tiny-frpc-ssh size < 5MB


# 说明

**当前是预览版本，不保证兼容性，目前仅供测试使用，不要用于生产环境!!!**
