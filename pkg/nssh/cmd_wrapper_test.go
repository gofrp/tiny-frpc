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

package nssh

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewCmdWrapperWithArgsPreservesArgsAndMasksDisplay(t *testing.T) {
	ctx := context.Background()
	args := []string{"-p", "2200", "v0@127.0.0.1", "tcp --proxy-name 'my ssh' --token 'secret pass'"}

	w := NewCmdWrapperWithArgs(ctx, "ssh", args)
	require.NotNil(t, w.cmd)
	require.Equal(t, append([]string{"ssh"}, args...), w.cmd.Args)
	require.NotContains(t, w.command, "secret pass")
	require.Contains(t, w.command, "--token ***")
}

func TestCmdWrapperEmptyAndCanceled(t *testing.T) {
	t.Run("empty command does not panic", func(t *testing.T) {
		w := NewCmdWrapper(context.Background(), "   ")
		err := w.ExecuteCommand(context.Background())
		require.Error(t, err)
		w.Close()
	})

	t.Run("canceled context stops before starting process", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		w := NewCmdWrapperWithArgs(ctx, "ssh", []string{"-V"})
		err := w.ExecuteCommand(ctx)
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("close before execute cancels safely", func(t *testing.T) {
		w := NewCmdWrapperWithArgs(context.Background(), "ssh", []string{"-V"})
		w.Close()
		err := w.ExecuteCommand(context.Background())
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, w.cmd.Stdout)
		require.Nil(t, w.cmd.Stderr)
	})
}

func TestTunnelOutputWriterDetectsSplitReadyMarkerOnce(t *testing.T) {
	var dst bytes.Buffer
	called := 0
	w := &tunnelOutputWriter{
		dst: &dst,
		onEstablished: func() {
			called++
		},
	}

	_, err := w.Write([]byte("\nfrp (via "))
	require.NoError(t, err)
	require.Equal(t, 0, called)

	_, err = w.Write([]byte("SSH) (Ctrl+C to quit)\nfrp (via SSH)\n"))
	require.NoError(t, err)
	require.Equal(t, 1, called)
	require.Equal(t, "\nfrp (via SSH) (Ctrl+C to quit)\nfrp (via SSH)\n", dst.String())
}
