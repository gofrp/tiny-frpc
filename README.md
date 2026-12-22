# tiny-frpc

English | [中文](README_zh.md)

# Introduction

As of version v0.53.0, frp has supported the ssh tunnel mode [ssh tunnel gateway](https://github.com/fatedier/frp?tab=readme-ov-file#ssh-tunnel-gateway). Users can communicate with frps using the standard ssh protocol to accomplish reverse proxying. This mode operates independently from the frpc binary.

Many users need to use reverse proxying on low-end computers or embedded devices. These machines have limited memory and storage space, and as a result, may struggle to operate the original version of frpc normally. This project aims to provide the simplest possible implementation of a reverse proxy, achieving reverse proxying solely through the ssh protocol in conjunction with frps.

We offer two binary programs: the native ssh version (tiny-frpc-ssh) and the standalone version (tiny-frpc). Both of these programs parse the frpc's toml file (conf/frpc_full_example.toml) to complete reverse proxying via communication with frps.

* The native ssh version requires that your machine already has an ssh program installed; otherwise, it cannot be used. This binary file is smaller.

* The standalone version does not rely on any ssh program on your local machine. It prefers existing keys under `~/.ssh/` (`id_rsa`, `id_ed25519`, `id_ecdsa`) and falls back to an ephemeral in-memory `ed25519` key when none are available, so it works out of the box on embedded or read-only systems. Both versions support automatic exponential-backoff reconnect and SSH keepalive.


# Usage

## 1. Download tiny-frpc
Users decide whether to use the native ssh version or the standalone version. Please navigate to this project's [releases](https://github.com/gofrp/tiny-frpc/releases) to download.


## 2. Prepare the frpc toml file
Note: This project only supports the toml file format. Only `token` authentication is supported (`oidc`, `visitors`, `requestHeaders`, and `routeByHTTPUser` are not supported in SSH tunnel mode; `clientID` is supported for single-proxy configs only, and proxy-level `metadatas` are supported), and proxy/auth values such as proxy name, user, and token must not contain whitespace.
After decompressing the package, there will be a minimal usage configuration. For a full configuration, refer to this project's conf/frpc_full_example.toml.

For example, the minimal configuration of frps is:
```
# frps.toml

bindPort = 7000

vhostHTTPPort = 80

sshTunnelGateway.bindPort = 2200
```

And the configuration for tiny-frpc is:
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

## 3. Running
> ./tiny-frpc -c frpc.toml

or

> ./tiny-frpc-ssh -c frpc.toml

Optional SSH server host key verification:

> ./tiny-frpc -c frpc.toml -ssh-host-key-fingerprint SHA256:<fingerprint>

or

> ./tiny-frpc -c frpc.toml -ssh-known-hosts /path/to/known_hosts
> ./tiny-frpc-ssh -c frpc.toml -ssh-known-hosts /path/to/known_hosts

For TCP service:

> nc -zv x.x.x.x 6000

or

> telnet x.x.x.x 6000

You can test whether the intranet port has been successfully proxying to the public network. If it has, you can access the TCP service from the public network.

For HTTP service:

Assuming that the domain name 'test-tiny-frpc.frps.com' is resolved to the machine where frps resides, you can access the intranet's HTTP services through:

> curl -v 'http://test-tiny-frpc.frps.com/'

## 4. Run as a Service

### systemd (Linux)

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

### OpenWrt (procd)

Save as `/etc/init.d/tiny-frpc` (`chmod +x /etc/init.d/tiny-frpc`, then `/etc/init.d/tiny-frpc enable && /etc/init.d/tiny-frpc start`):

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



# Principle
![how tiny frpc works](doc/pic/architecture.png)

# Contributing

We welcome contributions to the tiny-frpc project. If you're interested in helping, you can find the contributing guidelines in our [CONTRIBUTING.md](CONTRIBUTING.md) file. We look forward to your pull requests and issue reports.


# FAQ

## What is the relationship with frp?
tiny-frpc is not a project that replaces frp. It is a side project of frp. While frp includes both frpc (the client) and frps (the server), tiny-frpc is a slimmed-down version of frpc.

## What is the relationship with frpc?
tiny-frpc is a slim version of frpc, offering a subset of frpc's features focused on providing the most minimalistic reverse proxy capabilities. It uses the SSH protocol to communicate with frps.

## Use Cases
tiny-frpc is suitable for resource-sensitive devices, such as micro-embedded systems.

- **frpc File Size**: < 15MB
- **tiny-frpc Size**: < 7MB
- **tiny-frpc-ssh Size**: < 5MB


# Disclaimer

**This is currently a preview version. Compatibility is not guaranteed. It is presently for testing purposes only and should not be used in production environments!**
