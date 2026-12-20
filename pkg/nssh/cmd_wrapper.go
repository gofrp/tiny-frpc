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
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/gofrp/tiny-frpc/pkg/util"
	"github.com/gofrp/tiny-frpc/pkg/util/log"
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

// ExecuteCommand starts the process, drains stdout/stderr pipes, and waits for exit.
func (cs *CmdWrapper) ExecuteCommand(ctx context.Context) error {
	if cs.cmd == nil {
		return errors.New("empty command")
	}

	stdoutPipe, err := cs.cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("create stdout pipe error: %w", err)
	}

	stderrPipe, err := cs.cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("create stderr pipe error: %w", err)
	}

	cs.mu.Lock()
	if cs.closed || ctx.Err() != nil {
		cs.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return context.Canceled
	}
	if err := cs.cmd.Start(); err != nil {
		cs.mu.Unlock()
		return err
	}
	cs.mu.Unlock()

	var pipeWg sync.WaitGroup
	pipeWg.Add(2)
	go func() {
		defer pipeWg.Done()
		cs.readPipe(bufio.NewReader(stdoutPipe))
	}()
	go func() {
		defer pipeWg.Done()
		cs.readPipe(bufio.NewReader(stderrPipe))
	}()

	// Drain pipes before Wait as required by os/exec to avoid races and truncated output.
	pipeWg.Wait()

	waitErr := cs.cmd.Wait()
	cs.mu.Lock()
	cs.exited = true
	cs.mu.Unlock()

	if waitErr != nil && ctx.Err() == nil {
		log.Errorf("run cmd: [%v] get error: %v", cs.command, waitErr)
	}
	return waitErr
}

func (cs *CmdWrapper) readPipe(pipe *bufio.Reader) {
	for {
		line, err := pipe.ReadString('\n')
		if len(line) > 0 {
			// Print raw subprocess output directly without adding extra newlines.
			fmt.Print(line)
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
				log.Errorf("read cmd output error: %v", err)
			}
			return
		}
	}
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
