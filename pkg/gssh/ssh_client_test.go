// Copyright 2024 gofrp (https://github.com/gofrp)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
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
	"encoding/pem"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func writeEd25519PrivateKey(t *testing.T, path string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)

	block, err := ssh.MarshalPrivateKey(priv, "")
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(block), 0o600))
}

func TestLoadPrivateKeyAuthFromDir(t *testing.T) {
	t.Run("fallback to id_ed25519 when id_rsa missing", func(t *testing.T) {
		dir := t.TempDir()
		edPath := filepath.Join(dir, "id_ed25519")
		writeEd25519PrivateKey(t, edPath)

		auth, usedPath, err := loadPrivateKeyAuthFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, auth)
		require.Equal(t, edPath, usedPath)
	})

	t.Run("missing all default keys returns error", func(t *testing.T) {
		dir := t.TempDir()
		_, _, err := loadPrivateKeyAuthFromDir(dir)
		require.ErrorIs(t, err, errNoDefaultPrivateKey)
	})

	t.Run("corrupt key returns parse error", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "id_rsa"), []byte("not-a-key"), 0o600))

		_, _, err := loadPrivateKeyAuthFromDir(dir)
		require.Error(t, err)
		require.Contains(t, err.Error(), "unable to parse private key")
	})
}

func TestResolveAuthMethodFromDirFallbackToEphemeral(t *testing.T) {
	t.Run("empty dir falls back to ephemeral key without writing files", func(t *testing.T) {
		dir := t.TempDir()
		auth, err := resolveAuthMethodFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, auth)

		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Empty(t, entries)
	})

	t.Run("corrupt local key falls back to ephemeral key", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "id_rsa"), []byte("not-a-key"), 0o600))

		auth, err := resolveAuthMethodFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, auth)
	})

	t.Run("valid local key is preferred", func(t *testing.T) {
		dir := t.TempDir()
		writeEd25519PrivateKey(t, filepath.Join(dir, "id_ed25519"))

		auth, err := resolveAuthMethodFromDir(dir)
		require.NoError(t, err)
		require.NotNil(t, auth)
	})
}

func TestStartContextCanceledReturnsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	client := &TunnelClient{
		localAddr: "127.0.0.1:8080",
		sshServer: "127.0.0.1:2200",
		command:   "tcp --remote-port 6000",
	}
	err := client.StartContext(ctx)
	require.ErrorIs(t, err, context.Canceled)
	// Close should be idempotent even when not connected.
	client.Close()
}

func TestCappedBuffer(t *testing.T) {
	b := &cappedBuffer{max: 5}
	n, err := b.Write([]byte("abcdef"))
	require.NoError(t, err)
	require.Equal(t, 6, n)
	require.Equal(t, "abcde", b.String())

	n, err = b.Write([]byte("xyz"))
	require.NoError(t, err)
	require.Equal(t, 3, n)
	require.Equal(t, "abcde", b.String())
}

// memPipeEnd implements one direction of a buffered, in-memory net.Conn (zero OS sockets).
type memPipeBuf struct {
	mu       sync.Mutex
	cond     *sync.Cond
	buf      bytes.Buffer
	closed   bool
	deadline time.Time
}

func newMemPipeBuf() *memPipeBuf {
	b := &memPipeBuf{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *memPipeBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	n, _ := b.buf.Write(p)
	b.cond.Broadcast()
	return n, nil
}

func (b *memPipeBuf) Read(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for b.buf.Len() == 0 {
		if b.closed {
			return 0, io.EOF
		}
		if !b.deadline.IsZero() {
			remain := time.Until(b.deadline)
			if remain <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			timer := time.AfterFunc(remain, func() {
				b.mu.Lock()
				b.cond.Broadcast()
				b.mu.Unlock()
			})
			b.cond.Wait()
			timer.Stop()
			continue
		}
		b.cond.Wait()
	}
	return b.buf.Read(p)
}

func (b *memPipeBuf) Close() {
	b.mu.Lock()
	b.closed = true
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *memPipeBuf) SetDeadline(t time.Time) {
	b.mu.Lock()
	b.deadline = t
	b.cond.Broadcast()
	b.mu.Unlock()
}

type memAddr string

func (a memAddr) Network() string { return "mem" }
func (a memAddr) String() string  { return string(a) }

type memConn struct {
	r, w   *memPipeBuf
	local  net.Addr
	remote net.Addr
}

func newBufferedMemPipe() (net.Conn, net.Conn) {
	c2s := newMemPipeBuf()
	s2c := newMemPipeBuf()
	c1 := &memConn{r: s2c, w: c2s, local: memAddr("127.0.0.1:50000"), remote: memAddr("127.0.0.1:2200")}
	c2 := &memConn{r: c2s, w: s2c, local: memAddr("127.0.0.1:2200"), remote: memAddr("127.0.0.1:50000")}
	return c1, c2
}

func (c *memConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *memConn) Write(p []byte) (int, error) { return c.w.Write(p) }
func (c *memConn) Close() error {
	c.r.Close()
	c.w.Close()
	return nil
}
func (c *memConn) LocalAddr() net.Addr                { return c.local }
func (c *memConn) RemoteAddr() net.Addr               { return c.remote }
func (c *memConn) SetDeadline(t time.Time) error      { c.r.SetDeadline(t); return nil }
func (c *memConn) SetReadDeadline(t time.Time) error  { c.r.SetDeadline(t); return nil }
func (c *memConn) SetWriteDeadline(t time.Time) error { return nil }

type mockSSHBehavior struct {
	banner          string
	closeSessionNow bool
	hangKeepalive   bool
}

// newInMemorySSHServer runs an SSH server strictly over in-memory buffers with zero OS sockets or network traffic.
func newInMemorySSHServer(t *testing.T, behavior mockSSHBehavior) (ssh.PublicKey, func(ctx context.Context, addr string) (net.Conn, error), func()) {
	t.Helper()

	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	require.NoError(t, err)

	serverCfg := &ssh.ServerConfig{NoClientAuth: true}
	serverCfg.AddHostKey(hostSigner)

	var (
		mu    sync.Mutex
		conns []net.Conn
		wg    sync.WaitGroup
	)

	dialFn := func(ctx context.Context, _ string) (net.Conn, error) {
		clientSide, serverSide := newBufferedMemPipe()
		mu.Lock()
		conns = append(conns, clientSide, serverSide)
		mu.Unlock()

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer serverSide.Close()

			sConn, chans, reqs, err := ssh.NewServerConn(serverSide, serverCfg)
			if err != nil {
				return
			}
			defer sConn.Close()

			go func() {
				for req := range reqs {
					switch req.Type {
					case "tcpip-forward":
						_ = req.Reply(true, nil)
					case "keepalive@openssh.com":
						if !behavior.hangKeepalive {
							_ = req.Reply(true, nil)
						}
					case "cancel-tcpip-forward":
						if !behavior.hangKeepalive {
							_ = req.Reply(true, nil)
						}
					default:
						if req.WantReply {
							_ = req.Reply(false, nil)
						}
					}
				}
			}()

			for newCh := range chans {
				if newCh.ChannelType() != "session" {
					_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
					continue
				}
				ch, chReqs, err := newCh.Accept()
				if err != nil {
					continue
				}
				go func() {
					defer ch.Close()
					for req := range chReqs {
						if req.Type != "exec" {
							if req.WantReply {
								_ = req.Reply(false, nil)
							}
							continue
						}
						_ = req.Reply(true, nil)
						if behavior.banner != "" {
							_, _ = ch.Write([]byte(behavior.banner))
						}
						if behavior.closeSessionNow {
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: 1}))
							return
						}
						<-chReqs
						return
					}
				}()
			}
		}()

		return clientSide, nil
	}

	cleanup := func() {
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		wg.Wait()
	}

	return hostSigner.PublicKey(), dialFn, cleanup
}

func newTestTunnelClient(t *testing.T, serverAddr string, hostKeyCB ssh.HostKeyCallback, dialFn func(context.Context, string) (net.Conn, error)) *TunnelClient {
	t.Helper()
	authMethod, err := newEphemeralAuthMethod()
	require.NoError(t, err)
	return &TunnelClient{
		localAddr:         "127.0.0.1:8080",
		sshServer:         serverAddr,
		command:           "tcp --proxy-name test --remote-port 6000",
		authMethod:        authMethod,
		hostKeyCallback:   hostKeyCB,
		dialFn:            dialFn,
		dialTimeout:       2 * time.Second,
		keepAliveInterval: 50 * time.Millisecond,
		keepAliveTimeout:  50 * time.Millisecond,
	}
}

func TestTunnelClientInMemoryLifecycle(t *testing.T) {
	t.Run("banner triggers onEstablished and ctx cancels cleanly", func(t *testing.T) {
		hostPub, dialFn, cleanup := newInMemorySSHServer(t, mockSSHBehavior{
			banner: "\nfrp (via SSH) (Ctrl+C to quit)\n",
		})
		defer cleanup()

		fp := ssh.FingerprintSHA256(hostPub)
		cb, err := BuildHostKeyCallback(fp, "")
		require.NoError(t, err)

		client := newTestTunnelClient(t, "example.com:2200", cb, dialFn)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var established atomic.Int32
		errCh := make(chan error, 1)
		go func() {
			errCh <- client.StartContextWithNotify(ctx, func() {
				established.Add(1)
				cancel()
			})
		}()

		select {
		case err := <-errCh:
			require.ErrorIs(t, err, context.Canceled)
			require.Equal(t, int32(1), established.Load())
		case <-time.After(3 * time.Second):
			t.Fatal("StartContextWithNotify did not shut down promptly on cancellation")
		}
	})

	t.Run("keepalive timeout unblocks without hanging on listener close", func(t *testing.T) {
		_, dialFn, cleanup := newInMemorySSHServer(t, mockSSHBehavior{
			banner:        "\nfrp (via SSH) (Ctrl+C to quit)\n",
			hangKeepalive: true,
		})
		defer cleanup()

		client := newTestTunnelClient(t, "example.com:2200", ssh.InsecureIgnoreHostKey(), dialFn)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		err := client.StartContext(ctx)
		require.Error(t, err)
		require.NoError(t, ctx.Err(), "keepalive timeout should return before outer test deadline")
	})

	t.Run("server session exit before banner does not trigger onEstablished", func(t *testing.T) {
		_, dialFn, cleanup := newInMemorySSHServer(t, mockSSHBehavior{
			closeSessionNow: true,
		})
		defer cleanup()

		client := newTestTunnelClient(t, "example.com:2200", ssh.InsecureIgnoreHostKey(), dialFn)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		var established atomic.Int32
		err := client.StartContextWithNotify(ctx, func() {
			established.Add(1)
		})
		require.Error(t, err)
		require.Equal(t, int32(0), established.Load())
	})
}

func TestBuildHostKeyCallbackVerification(t *testing.T) {
	t.Run("rejects conflicting or malformed options", func(t *testing.T) {
		_, err := BuildHostKeyCallback("SHA256:abc", "/tmp/known_hosts")
		require.Error(t, err)

		_, err = BuildHostKeyCallback("invalid-fp", "")
		require.Error(t, err)
	})

	t.Run("fingerprint mismatch fails handshake", func(t *testing.T) {
		_, dialFn, cleanup := newInMemorySSHServer(t, mockSSHBehavior{
			banner: "\nfrp (via SSH) (Ctrl+C to quit)\n",
		})
		defer cleanup()

		cb, err := BuildHostKeyCallback("SHA256:wrongfingerprintvalue", "")
		require.NoError(t, err)

		client := newTestTunnelClient(t, "example.com:2200", cb, dialFn)
		err = client.StartContext(context.Background())
		require.Error(t, err)
		require.Contains(t, err.Error(), "fingerprint mismatch")
	})

	t.Run("known_hosts verifies matching host key", func(t *testing.T) {
		hostPub, dialFn, cleanup := newInMemorySSHServer(t, mockSSHBehavior{
			banner: "\nfrp (via SSH) (Ctrl+C to quit)\n",
		})
		defer cleanup()

		khPath := filepath.Join(t.TempDir(), "known_hosts")
		line := knownhosts.Line([]string{"[example.com]:2200"}, hostPub)
		require.NoError(t, os.WriteFile(khPath, []byte(line+"\n"), 0o600))

		cb, err := BuildHostKeyCallback("", khPath)
		require.NoError(t, err)

		client := newTestTunnelClient(t, "example.com:2200", cb, dialFn)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		err = client.StartContextWithNotify(ctx, func() {
			cancel()
		})
		require.ErrorIs(t, err, context.Canceled)
	})
}
