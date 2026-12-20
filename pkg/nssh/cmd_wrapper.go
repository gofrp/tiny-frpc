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

package nssh

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/gofrp/tiny-frpc/pkg/util"
	"github.com/gofrp/tiny-frpc/pkg/util/log"
)

const (
	defaultWaitDelay  = 3 * time.Second
	tunnelReadyMarker = "frp (via SSH)"
)

type CmdWrapper struct {
	command string
	cmd     *exec.Cmd

	mu     sync.Mutex
	closed bool
	exited bool
}

// NewCmdWrapperWithArgs creates a command wrapper with explicit args to avoid whitespace splitting.
func NewCmdWrapperWithArgs(ctx context.Context, name string, args []string) *CmdWrapper {
	if name == "" {
		return &CmdWrapper{}
	}
	copiedArgs := append([]string(nil), args...)
	display := strings.TrimSpace(name + " " + strings.Join(util.MaskSensitiveArgs(copiedArgs), " "))
	return &CmdWrapper{
		cmd:     exec.CommandContext(ctx, name, copiedArgs...),
		command: display,
	}
}

func NewCmdWrapper(ctx context.Context, command string) *CmdWrapper {
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return &CmdWrapper{command: command}
	}
	return NewCmdWrapperWithArgs(ctx, parts[0], parts[1:])
}

// ExecuteCommand starts the process and waits for exit.
func (cs *CmdWrapper) ExecuteCommand(ctx context.Context) error {
	return cs.ExecuteCommandWithNotify(ctx, nil)
}

// ExecuteCommandWithNotify starts the process, forwards output with bounded pipe drain, and invokes onEstablished on tunnel ready.
func (cs *CmdWrapper) ExecuteCommandWithNotify(ctx context.Context, onEstablished func()) error {
	if cs.cmd == nil {
		return errors.New("empty command")
	}

	cs.mu.Lock()
	if cs.closed || ctx.Err() != nil {
		cs.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return context.Canceled
	}

	// Bound I/O pipe draining so a lingering ProxyCommand helper cannot block shutdown or reconnect.
	cs.cmd.WaitDelay = defaultWaitDelay
	cs.cmd.Stderr = os.Stderr
	if onEstablished != nil {
		cs.cmd.Stdout = &tunnelOutputWriter{
			dst:           os.Stdout,
			onEstablished: onEstablished,
		}
	} else {
		cs.cmd.Stdout = os.Stdout
	}

	if err := cs.cmd.Start(); err != nil {
		cs.mu.Unlock()
		return err
	}
	cs.mu.Unlock()

	waitErr := cs.cmd.Wait()
	cs.mu.Lock()
	cs.exited = true
	cs.mu.Unlock()

	if waitErr != nil && ctx.Err() == nil {
		log.Errorf("run cmd: [%v] get error: %v", cs.command, waitErr)
	}
	return waitErr
}

func (cs *CmdWrapper) Close() {
	cs.mu.Lock()
	cs.closed = true
	var proc *os.Process
	if cs.cmd != nil && !cs.exited {
		proc = cs.cmd.Process
	}
	cs.mu.Unlock()

	if proc != nil {
		_ = proc.Kill()
	}
}

// tunnelOutputWriter forwards output to dst and fires onEstablished once frps prints the tunnel ready banner.
type tunnelOutputWriter struct {
	mu            sync.Mutex
	dst           io.Writer
	onEstablished func()
	established   bool
	tail          string
}

func (w *tunnelOutputWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	if w.onEstablished != nil && len(p) > 0 {
		w.observe(string(p))
	}
	return n, err
}

func (w *tunnelOutputWriter) observe(chunk string) {
	w.mu.Lock()
	if w.established {
		w.mu.Unlock()
		return
	}
	combined := w.tail + chunk
	if strings.Contains(combined, tunnelReadyMarker) {
		w.established = true
		w.tail = ""
		fn := w.onEstablished
		w.mu.Unlock()
		fn()
		return
	}
	maxTail := len(tunnelReadyMarker) - 1
	if len(combined) > maxTail {
		w.tail = combined[len(combined)-maxTail:]
	} else {
		w.tail = combined
	}
	w.mu.Unlock()
}
