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
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"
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
