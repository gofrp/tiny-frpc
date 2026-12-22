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
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/gofrp/tiny-frpc/pkg/util"
	"github.com/gofrp/tiny-frpc/pkg/util/log"
)

const (
	defaultDialTimeout       = 15 * time.Second
	defaultKeepAliveInterval = 30 * time.Second
	defaultKeepAliveTimeout  = 10 * time.Second
	maxSessionStderrBytes    = 4096
)

var (
	defaultPrivateKeyNames = []string{"id_rsa", "id_ed25519", "id_ecdsa"}
	errNoDefaultPrivateKey = errors.New("no default ssh private key found")

	defaultAuthOnce   sync.Once
	defaultAuthMethod ssh.AuthMethod
	defaultAuthErr    error
)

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
	hostKeyCallback   ssh.HostKeyCallback
	dialFn            func(ctx context.Context, addr string) (net.Conn, error)
	dialTimeout       time.Duration
	keepAliveInterval time.Duration
	keepAliveTimeout  time.Duration
}

// TunnelClientOption configures optional TunnelClient behavior.
type TunnelClientOption func(*TunnelClient)

// WithHostKeyCallback sets the SSH server host key verification callback.
func WithHostKeyCallback(cb ssh.HostKeyCallback) TunnelClientOption {
	return func(c *TunnelClient) {
		c.hostKeyCallback = cb
	}
}

// WithDialFunc overrides the transport dialer used to connect to sshServer.
func WithDialFunc(fn func(ctx context.Context, addr string) (net.Conn, error)) TunnelClientOption {
	return func(c *TunnelClient) {
		c.dialFn = fn
	}
}

// BuildHostKeyCallback constructs an SSH HostKeyCallback from either a SHA256 fingerprint or a known_hosts file.
func BuildHostKeyCallback(fingerprint, knownHostsPath string) (ssh.HostKeyCallback, error) {
	if fingerprint != "" && knownHostsPath != "" {
		return nil, errors.New("specify only one of ssh-host-key-fingerprint or ssh-known-hosts")
	}
	if fingerprint != "" {
		if !strings.HasPrefix(fingerprint, "SHA256:") || len(fingerprint) <= len("SHA256:") {
			return nil, fmt.Errorf("invalid ssh host key fingerprint %q: expected SHA256:<hash>", fingerprint)
		}
		return func(_ string, _ net.Addr, key ssh.PublicKey) error {
			got := ssh.FingerprintSHA256(key)
			if subtle.ConstantTimeCompare([]byte(got), []byte(fingerprint)) != 1 {
				return fmt.Errorf("ssh host key fingerprint mismatch: got %s, want %s", got, fingerprint)
			}
			return nil
		}, nil
	}
	if knownHostsPath != "" {
		cb, err := knownhosts.New(knownHostsPath)
		if err != nil {
			return nil, fmt.Errorf("load ssh known_hosts %s error: %w", knownHostsPath, err)
		}
		return cb, nil
	}
	return ssh.InsecureIgnoreHostKey(), nil
}

// getDefaultAuthMethod resolves and caches the SSH auth method once per process.
func getDefaultAuthMethod() (ssh.AuthMethod, error) {
	defaultAuthOnce.Do(func() {
		defaultAuthMethod, defaultAuthErr = loadOrCreateDefaultAuthMethod()
	})
	return defaultAuthMethod, defaultAuthErr
}

// loadOrCreateDefaultAuthMethod prefers local ~/.ssh keys and falls back to an ephemeral in-memory ed25519 key.
func loadOrCreateDefaultAuthMethod() (ssh.AuthMethod, error) {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		log.Warnf("failed to get home directory: %v, using ephemeral in-memory ed25519 key", err)
		return newEphemeralAuthMethod()
	}
	return resolveAuthMethodFromDir(filepath.Join(homeDir, ".ssh"))
}

func resolveAuthMethodFromDir(sshDir string) (ssh.AuthMethod, error) {
	authMethod, privateKeyPath, err := loadPrivateKeyAuthFromDir(sshDir)
	if err == nil {
		log.Infof("get ssh private key file: [%v] to communicate with frps by ssh protocol", privateKeyPath)
		return authMethod, nil
	}
	if errors.Is(err, errNoDefaultPrivateKey) {
		log.Infof("no default ssh private key found in: [%v], using ephemeral in-memory ed25519 key", sshDir)
	} else {
		log.Warnf("failed to load local ssh private key: %v, falling back to ephemeral in-memory ed25519 key", err)
	}
	return newEphemeralAuthMethod()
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
		return nil, "", errors.Join(errs...)
	}
	return nil, "", fmt.Errorf("%w in %s (tried: %v)", errNoDefaultPrivateKey, sshDir, defaultPrivateKeyNames)
}

// newEphemeralAuthMethod generates an in-memory ed25519 SSH auth method without writing to disk.
func newEphemeralAuthMethod() (ssh.AuthMethod, error) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("failed to generate ephemeral ed25519 key: %w", err)
	}
	signer, err := ssh.NewSignerFromKey(privKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create ephemeral ssh signer: %w", err)
	}
	return ssh.PublicKeys(signer), nil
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

func NewTunnelClient(localAddr string, sshServer string, command string, opts ...TunnelClientOption) (*TunnelClient, error) {
	authMethod, err := getDefaultAuthMethod()
	if err != nil {
		return nil, fmt.Errorf("failed to generate auth method: %w", err)
	}

	client := &TunnelClient{
		localAddr:         localAddr,
		sshServer:         sshServer,
		command:           command,
		authMethod:        authMethod,
		hostKeyCallback:   ssh.InsecureIgnoreHostKey(),
		dialTimeout:       defaultDialTimeout,
		keepAliveInterval: defaultKeepAliveInterval,
		keepAliveTimeout:  defaultKeepAliveTimeout,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(client)
		}
	}
	return client, nil
}

func (c *TunnelClient) Start() error {
	return c.StartContext(context.Background())
}

// StartContext opens an SSH tunnel and serves it until disconnected or ctx is canceled.
func (c *TunnelClient) StartContext(ctx context.Context) error {
	return c.StartContextWithNotify(ctx, nil)
}

// StartContextWithNotify opens an SSH tunnel and invokes onEstablished once the remote session starts.
func (c *TunnelClient) StartContextWithNotify(ctx context.Context, onEstablished func()) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	connCtx, connCancel := context.WithCancel(ctx)
	seq := c.setCancel(connCancel)

	var bgWg sync.WaitGroup
	var conn *ssh.Client
	var l net.Listener
	var session *ssh.Session
	defer func() {
		// Cancel context and close underlying SSH conn before listener/session so half-open sockets cannot hang.
		connCancel()
		c.clearCancel(seq)
		c.closeConn(conn, l)
		if session != nil {
			_ = session.Close()
		}
		bgWg.Wait()
	}()

	hostKeyCB := c.hostKeyCallback
	if hostKeyCB == nil {
		hostKeyCB = ssh.InsecureIgnoreHostKey()
	}

	config := &ssh.ClientConfig{
		User:            "v0",
		Auth:            []ssh.AuthMethod{c.authMethod},
		HostKeyCallback: hostKeyCB,
		Timeout:         c.dialTimeout,
	}

	var err error
	conn, err = c.dialSSH(connCtx, config)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if connCtx.Err() != nil {
		c.mu.Unlock()
		_ = conn.Close()
		conn = nil
		return connCtx.Err()
	}
	c.sshConn = conn
	c.mu.Unlock()

	// Capture conn directly so a delayed cancellation callback cannot close a later reconnect.
	thisConn := conn
	stopConnClose := context.AfterFunc(connCtx, func() {
		_ = thisConn.Close()
	})
	defer stopConnClose()

	// Start keepalive watchdog immediately so blocking setup calls (Listen/NewSession/Start) are protected.
	bgWg.Add(1)
	go func() {
		defer bgWg.Done()
		c.keepAlive(connCtx, thisConn, connCancel)
	}()

	l, err = thisConn.Listen("tcp", "0.0.0.0:80")
	if err != nil {
		return err
	}

	c.mu.Lock()
	if connCtx.Err() != nil {
		c.mu.Unlock()
		return connCtx.Err()
	}
	c.ln = l
	c.mu.Unlock()

	session, err = thisConn.NewSession()
	if err != nil {
		return err
	}

	outputBuf := &cappedBuffer{max: maxSessionStderrBytes}
	if onEstablished != nil {
		// Trigger onEstablished only once frps writes its ready banner to stdout.
		session.Stdout = util.NewTunnelReadyWriter(outputBuf, onEstablished)
	} else {
		session.Stdout = outputBuf
	}
	session.Stderr = outputBuf

	if err = session.Start(c.command); err != nil {
		return err
	}

	log.Infof("session start cmd [%v] success", util.MaskSensitiveCmd(c.command))

	// Watch remote session lifecycle so server-side closes trigger immediate reconnect.
	bgWg.Add(1)
	go func() {
		defer bgWg.Done()
		waitErr := session.Wait()
		if connCtx.Err() == nil {
			if waitErr != nil {
				log.Errorf("ssh session exited with error: %v, output: %v", waitErr, strings.TrimSpace(outputBuf.String()))
			} else {
				log.Warnf("ssh session closed by server, output: %v", strings.TrimSpace(outputBuf.String()))
			}
			connCancel()
		}
	}()

	return c.serveListener(connCtx, l)
}

// dialSSH performs TCP dialing and SSH handshake with timeout and context cancellation.
func (c *TunnelClient) dialSSH(ctx context.Context, config *ssh.ClientConfig) (*ssh.Client, error) {
	var (
		rawConn net.Conn
		err     error
	)
	if c.dialFn != nil {
		rawConn, err = c.dialFn(ctx, c.sshServer)
	} else {
		dialer := &net.Dialer{Timeout: c.dialTimeout}
		rawConn, err = dialer.DialContext(ctx, "tcp", c.sshServer)
	}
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
				// Canceling closes the connection via AfterFunc and unblocks SendRequest.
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
	// Only clear the cancel func registered by this StartContext call.
	if c.connSeq == seq {
		c.connCancel = nil
	}
	c.mu.Unlock()
}

// closeConn closes conn before ln so tcpListener.Close cannot block on half-open sockets.
func (c *TunnelClient) closeConn(conn *ssh.Client, ln net.Listener) {
	c.mu.Lock()
	if conn != nil && c.sshConn == conn {
		c.sshConn = nil
	}
	if ln != nil && c.ln == ln {
		c.ln = nil
	}
	c.mu.Unlock()

	if conn != nil {
		_ = conn.Close()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (c *TunnelClient) closeActiveConn() {
	c.mu.Lock()
	sshConn := c.sshConn
	ln := c.ln
	c.sshConn = nil
	c.ln = nil
	c.mu.Unlock()

	// Close underlying SSH connection before listener to avoid blocking on cancel-tcpip-forward.
	if sshConn != nil {
		_ = sshConn.Close()
	}
	if ln != nil {
		_ = ln.Close()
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

// cappedBuffer is a thread-safe bounded buffer for capturing remote stderr.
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
