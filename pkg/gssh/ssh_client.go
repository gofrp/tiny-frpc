// Copyright 2024 gofrp (https://github.com/gofrp)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package gssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/gofrp/tiny-frpc/pkg/util"
	"github.com/gofrp/tiny-frpc/pkg/util/log"
)

const (
	defaultDialTimeout       = 15 * time.Second
	defaultKeepAliveInterval = 30 * time.Second
	defaultKeepAliveTimeout  = 10 * time.Second
	maxSessionStderrBytes    = 4096
)

var defaultPrivateKeyNames = []string{"id_rsa", "id_ed25519", "id_ecdsa"}

type TunnelClient struct {
	localAddr string
	sshServer string
	command   string

	mu         sync.Mutex
	sshConn    *ssh.Client
	ln         net.Listener
	connCancel context.CancelFunc
	connSeq    uint64

	authMethod        ssh.AuthMethod
	dialTimeout       time.Duration
	keepAliveInterval time.Duration
	keepAliveTimeout  time.Duration
}

// loadDefaultPrivateKeyAuth 按常见私钥顺序依次加载默认 SSH 私钥
func loadDefaultPrivateKeyAuth() (ssh.AuthMethod, string, error) {
	usr, err := user.Current()
	if err != nil {
		return nil, "", fmt.Errorf("failed to get current user: %w", err)
	}
	return loadPrivateKeyAuthFromDir(filepath.Join(usr.HomeDir, ".ssh"))
}

func loadPrivateKeyAuthFromDir(sshDir string) (ssh.AuthMethod, string, error) {
	var errs []error
	for _, name := range defaultPrivateKeyNames {
		kPath := filepath.Join(sshDir, name)
		authMethod, err := publicKeyAuthFunc(kPath)
		if err == nil {
			return authMethod, kPath, nil
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		errs = append(errs, fmt.Errorf("%s: %w", kPath, err))
	}
	if len(errs) > 0 {
		return nil, "", fmt.Errorf("failed to load ssh private key: %w", errors.Join(errs...))
	}
	return nil, "", fmt.Errorf("no default ssh private key found in %s (tried: %v)", sshDir, defaultPrivateKeyNames)
}

func publicKeyAuthFunc(kPath string) (ssh.AuthMethod, error) {
	key, err := os.ReadFile(kPath)
	if err != nil {
		return nil, fmt.Errorf("unable to read private key: %w", err)
	}

	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("unable to parse private key: %w", err)
	}

	return ssh.PublicKeys(signer), nil
}

func NewTunnelClient(localAddr string, sshServer string, command string) (*TunnelClient, error) {
	authMethod, privateKeyPath, err := loadDefaultPrivateKeyAuth()
	if err != nil {
		return nil, fmt.Errorf("failed to generate auth method: %w", err)
	}

	log.Infof("get ssh private key file: [%v] to communicate with frps by ssh protocol", privateKeyPath)

	return &TunnelClient{
		localAddr:         localAddr,
		sshServer:         sshServer,
		command:           command,
		authMethod:        authMethod,
		dialTimeout:       defaultDialTimeout,
		keepAliveInterval: defaultKeepAliveInterval,
		keepAliveTimeout:  defaultKeepAliveTimeout,
	}, nil
}

func (c *TunnelClient) Start() error {
	return c.StartContext(context.Background())
}

// StartContext 建立一次 SSH 隧道并阻塞服务，支持上下文取消、心跳保活及异常退出时自动回收资源
func (c *TunnelClient) StartContext(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	connCtx, connCancel := context.WithCancel(ctx)
	seq := c.setCancel(connCancel)

	var bgWg sync.WaitGroup
	var session *ssh.Session
	defer func() {
		// 先取消上下文，再关闭会话/监听/底层连接，最后等待后台协程全部退出
		connCancel()
		c.clearCancel(seq)
		if session != nil {
			_ = session.Close()
		}
		c.closeActiveConn()
		bgWg.Wait()
	}()

	config := &ssh.ClientConfig{
		User:            "v0",
		Auth:            []ssh.AuthMethod{c.authMethod},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         c.dialTimeout,
	}

	conn, err := c.dialSSH(connCtx, config)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if connCtx.Err() != nil {
		c.mu.Unlock()
		_ = conn.Close()
		return connCtx.Err()
	}
	c.sshConn = conn
	c.mu.Unlock()

	// 上下文取消时立即关闭活跃连接，解除 Listen/Session/Accept/KeepAlive 阻塞
	stopConnClose := context.AfterFunc(connCtx, func() {
		c.closeActiveConn()
	})
	defer stopConnClose()

	l, err := conn.Listen("tcp", "0.0.0.0:80")
	if err != nil {
		return err
	}

	c.mu.Lock()
	if connCtx.Err() != nil {
		c.mu.Unlock()
		_ = l.Close()
		return connCtx.Err()
	}
	c.ln = l
	c.mu.Unlock()

	session, err = conn.NewSession()
	if err != nil {
		return err
	}

	stderrBuf := &cappedBuffer{max: maxSessionStderrBytes}
	session.Stderr = stderrBuf

	if err = session.Start(c.command); err != nil {
		return err
	}

	log.Infof("session start cmd [%v] success", util.MaskSensitiveCmd(c.command))

	// 监听远端 session 生命周期，若 frps 主动结束会话则立刻触发断开重连
	bgWg.Add(1)
	go func() {
		defer bgWg.Done()
		waitErr := session.Wait()
		if connCtx.Err() == nil {
			if waitErr != nil {
				log.Errorf("ssh session exited with error: %v, stderr: %v", waitErr, strings.TrimSpace(stderrBuf.String()))
			} else {
				log.Warnf("ssh session closed by server")
			}
			connCancel()
		}
	}()

	// 定期发送 SSH keepalive，及时感知 NAT 超时或半开断连
	bgWg.Add(1)
	go func() {
		defer bgWg.Done()
		c.keepAlive(connCtx, conn, connCancel)
	}()

	return c.serveListener(connCtx, l)
}

// dialSSH 支持超时与 context 取消的 TCP 建连及 SSH 握手
func (c *TunnelClient) dialSSH(ctx context.Context, config *ssh.ClientConfig) (*ssh.Client, error) {
	dialer := &net.Dialer{Timeout: c.dialTimeout}
	rawConn, err := dialer.DialContext(ctx, "tcp", c.sshServer)
	if err != nil {
		return nil, err
	}

	if c.dialTimeout > 0 {
		_ = rawConn.SetDeadline(time.Now().Add(c.dialTimeout))
	}

	stopClose := context.AfterFunc(ctx, func() {
		_ = rawConn.Close()
	})
	sshClientConn, chans, reqs, err := ssh.NewClientConn(rawConn, c.sshServer, config)
	if !stopClose() {
		if sshClientConn != nil {
			_ = sshClientConn.Close()
		} else {
			_ = rawConn.Close()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		return nil, context.Canceled
	}
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}

	_ = rawConn.SetDeadline(time.Time{})
	return ssh.NewClient(sshClientConn, chans, reqs), nil
}

func (c *TunnelClient) keepAlive(ctx context.Context, conn *ssh.Client, cancel context.CancelFunc) {
	if c.keepAliveInterval <= 0 {
		return
	}
	ticker := time.NewTicker(c.keepAliveInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reqDone := make(chan error, 1)
			go func() {
				_, _, err := conn.SendRequest("keepalive@openssh.com", true, nil)
				reqDone <- err
			}()

			timer := time.NewTimer(c.keepAliveTimeout)
			select {
			case err := <-reqDone:
				timer.Stop()
				if err != nil {
					if ctx.Err() == nil {
						log.Warnf("ssh keepalive failed: %v", err)
						cancel()
					}
					return
				}
			case <-timer.C:
				log.Warnf("ssh keepalive timeout: %v", c.keepAliveTimeout)
				cancel()
				// cancel 会触发 AfterFunc 关闭连接，解除 SendRequest 阻塞
				<-reqDone
				return
			case <-ctx.Done():
				timer.Stop()
				<-reqDone
				return
			}
		}
	}
}

func (c *TunnelClient) Close() {
	c.mu.Lock()
	cancel := c.connCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	c.closeActiveConn()
}

func (c *TunnelClient) setCancel(cancel context.CancelFunc) uint64 {
	c.mu.Lock()
	c.connSeq++
	seq := c.connSeq
	c.connCancel = cancel
	c.mu.Unlock()
	return seq
}

func (c *TunnelClient) clearCancel(seq uint64) {
	c.mu.Lock()
	// 仅清理本次 StartContext 注册的 cancel，避免误清后续重连的 cancel
	if c.connSeq == seq {
		c.connCancel = nil
	}
	c.mu.Unlock()
}

func (c *TunnelClient) closeActiveConn() {
	c.mu.Lock()
	ln := c.ln
	sshConn := c.sshConn
	c.ln = nil
	c.sshConn = nil
	c.mu.Unlock()

	if ln != nil {
		_ = ln.Close()
	}
	if sshConn != nil {
		_ = sshConn.Close()
	}
}

func (c *TunnelClient) serveListener(ctx context.Context, ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Errorf("ssh tunnel client accept error: %v", err)
			return err
		}

		log.Infof("accept a new connection. remote: %v, local: %v", conn.RemoteAddr().String(), conn.LocalAddr().String())

		go c.handleConn(conn)
	}
}

func (c *TunnelClient) handleConn(conn net.Conn) {
	defer conn.Close()
	local, err := net.DialTimeout("tcp", c.localAddr, c.dialTimeout)
	if err != nil {
		log.Errorf("ssh tunnel client dial %v error: %v", c.localAddr, err)
		return
	}
	_, _ = util.Join(local, conn)
}

// cappedBuffer 有界缓冲区，用于安全收集远端 stderr 防止内存无限增长
type cappedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remain := b.max - b.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			_, _ = b.buf.Write(p[:remain])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
