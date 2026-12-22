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

//go:build nssh
// +build nssh

package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrp/tiny-frpc/pkg/config"
	v1 "github.com/gofrp/tiny-frpc/pkg/config/v1"
	"github.com/gofrp/tiny-frpc/pkg/nssh"
	"github.com/gofrp/tiny-frpc/pkg/util"
	"github.com/gofrp/tiny-frpc/pkg/util/log"
)

type NativeSSHRun struct {
	commonCfg *v1.ClientCommonConfig
	pxyCfg    []v1.ProxyConfigurer
	vCfg      []v1.VisitorConfigurer
	sshOpts   SSHOptions

	wg *sync.WaitGroup
	mu *sync.RWMutex

	cws        map[int]*nssh.CmdWrapper
	ctx        context.Context
	cancelFunc context.CancelFunc
}

func NewRunner(commonCfg *v1.ClientCommonConfig, pxyCfg []v1.ProxyConfigurer, vCfg []v1.VisitorConfigurer, sshOpts SSHOptions) (*NativeSSHRun, error) {
	log.Infof("init native ssh runner")

	ctx, cancelFunc := context.WithCancel(context.Background())

	return &NativeSSHRun{
		commonCfg: commonCfg,
		pxyCfg:    pxyCfg,
		vCfg:      vCfg,
		sshOpts:   sshOpts,

		wg: new(sync.WaitGroup),
		mu: &sync.RWMutex{},

		cws:        make(map[int]*nssh.CmdWrapper),
		ctx:        ctx,
		cancelFunc: cancelFunc,
	}, nil
}

func (nr *NativeSSHRun) Run() error {
	if nr.sshOpts.HostKeyFingerprint != "" {
		return errors.New("ssh-host-key-fingerprint is only supported in standalone tiny-frpc; use -ssh-known-hosts for tiny-frpc-ssh")
	}

	cmdParams, err := config.ParseFRPCConfigToSSHArgs(nr.commonCfg, nr.pxyCfg, nr.vCfg)
	if err != nil {
		return err
	}
	if len(cmdParams) == 0 {
		return errors.New("no proxies to run")
	}

	cmdParams, err = config.ApplyKnownHosts(cmdParams, nr.sshOpts.KnownHostsPath)
	if err != nil {
		return err
	}

	// Fail fast if ssh binary is missing instead of retrying indefinitely.
	if _, err := exec.LookPath("ssh"); err != nil {
		return fmt.Errorf("ssh binary not found: %w", err)
	}

	log.Infof("proxy total len: %v", len(cmdParams))

	for i, param := range cmdParams {
		nr.wg.Add(1)

		go func(param config.NativeSSHParam, idx int) {
			defer nr.wg.Done()

			maskedCmd := strings.TrimSpace(param.Name + " " + strings.Join(util.MaskSensitiveArgs(param.Args), " "))
			backoff := util.NewBackoff(util.DefaultBackoffInitial, util.DefaultBackoffMax)

			// Reconnect with exponential backoff until shutdown context is canceled.
			for nr.ctx.Err() == nil {
				var establishedNano atomic.Int64
				log.Infof("start to run: %v", maskedCmd)

				cmdWrapper := nssh.NewCmdWrapperWithArgs(nr.ctx, param.Name, param.Args)

				nr.mu.Lock()
				if nr.ctx.Err() != nil {
					nr.mu.Unlock()
					return
				}
				nr.cws[idx] = cmdWrapper
				nr.mu.Unlock()

				err := cmdWrapper.ExecuteCommandWithNotify(nr.ctx, func() {
					establishedNano.Store(time.Now().UnixNano())
				})

				nr.mu.Lock()
				delete(nr.cws, idx)
				nr.mu.Unlock()

				if nr.ctx.Err() != nil {
					return
				}

				// Reset backoff only after frps confirmed the tunnel and it stayed healthy.
				if ts := establishedNano.Load(); ts > 0 && time.Since(time.Unix(0, ts)) >= util.DefaultBackoffResetDuration {
					backoff.Reset()
				}
				wait := backoff.Next()
				log.Errorf("cmd: %v exited with error: %v, retry after: %v", maskedCmd, err, wait)

				if !util.SleepWithContext(nr.ctx, wait) {
					return
				}
			}
		}(param, i)
	}

	nr.wg.Wait()

	log.Infof("stopping native ssh tunnel to frps")

	return nil
}

func (nr *NativeSSHRun) Close() error {
	// Cancel context first to stop new launches/reconnects, then terminate active processes.
	nr.cancelFunc()

	nr.mu.Lock()
	defer nr.mu.Unlock()

	for _, c := range nr.cws {
		c.Close()
	}

	return nil
}
