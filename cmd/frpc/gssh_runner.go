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

//go:build !nssh
// +build !nssh

package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrp/tiny-frpc/pkg/config"
	v1 "github.com/gofrp/tiny-frpc/pkg/config/v1"
	"github.com/gofrp/tiny-frpc/pkg/gssh"
	"github.com/gofrp/tiny-frpc/pkg/util"
	"github.com/gofrp/tiny-frpc/pkg/util/log"
)

type GoSSHRun struct {
	commonCfg *v1.ClientCommonConfig
	pxyCfg    []v1.ProxyConfigurer
	vCfg      []v1.VisitorConfigurer
	sshOpts   SSHOptions

	wg *sync.WaitGroup
	mu *sync.RWMutex

	tcs        map[int]*gssh.TunnelClient
	ctx        context.Context
	cancelFunc context.CancelFunc
}

func NewRunner(commonCfg *v1.ClientCommonConfig, pxyCfg []v1.ProxyConfigurer, vCfg []v1.VisitorConfigurer, sshOpts SSHOptions) (*GoSSHRun, error) {
	log.Infof("init go ssh runner")

	ctx, cancelFunc := context.WithCancel(context.Background())

	return &GoSSHRun{
		commonCfg: commonCfg,
		pxyCfg:    pxyCfg,
		vCfg:      vCfg,
		sshOpts:   sshOpts,

		wg: new(sync.WaitGroup),
		mu: &sync.RWMutex{},

		tcs:        make(map[int]*gssh.TunnelClient),
		ctx:        ctx,
		cancelFunc: cancelFunc,
	}, nil
}

func (gr *GoSSHRun) Run() error {
	params, err := config.ParseFRPCConfigToGoSSHParam(gr.commonCfg, gr.pxyCfg, gr.vCfg)
	if err != nil {
		return err
	}
	if len(params) == 0 {
		return errors.New("no proxies to run")
	}

	hostKeyCB, err := gssh.BuildHostKeyCallback(gr.sshOpts.HostKeyFingerprint, gr.sshOpts.KnownHostsPath)
	if err != nil {
		return err
	}

	log.Infof("proxy total len: %v", len(params))

	// Initialize all clients up front so fatal local errors (e.g. missing key) fail fast.
	clients := make([]*gssh.TunnelClient, len(params))
	for i, cmd := range params {
		tc, err := gssh.NewTunnelClient(cmd.LocalAddr, cmd.ServerAddr, cmd.SSHExtraCmd, gssh.WithHostKeyCallback(hostKeyCB))
		if err != nil {
			return fmt.Errorf("new ssh tunnel client error: %w", err)
		}
		clients[i] = tc
	}

	// Register clients under lock after checking ctx to avoid racing with Close.
	gr.mu.Lock()
	if gr.ctx.Err() != nil {
		gr.mu.Unlock()
		return nil
	}
	for i, tc := range clients {
		gr.tcs[i] = tc
	}
	gr.mu.Unlock()

	for i, cmd := range params {
		gr.wg.Add(1)

		go func(cmd config.GoSSHParam, tc *gssh.TunnelClient, idx int) {
			defer gr.wg.Done()
			defer func() {
				gr.mu.Lock()
				delete(gr.tcs, idx)
				gr.mu.Unlock()
			}()

			maskedCmd := util.MaskSensitiveCmd(cmd.SSHExtraCmd)
			backoff := util.NewBackoff(util.DefaultBackoffInitial, util.DefaultBackoffMax)

			// Reconnect with exponential backoff until shutdown context is canceled.
			for gr.ctx.Err() == nil {
				var establishedNano atomic.Int64
				log.Infof("start to run local: %v, server: %v, cmd: %v", cmd.LocalAddr, cmd.ServerAddr, maskedCmd)

				err := tc.StartContextWithNotify(gr.ctx, func() {
					establishedNano.Store(time.Now().UnixNano())
				})
				if gr.ctx.Err() != nil {
					return
				}

				// Reset backoff only after the tunnel was actually established and stayed healthy.
				if ts := establishedNano.Load(); ts > 0 && time.Since(time.Unix(0, ts)) >= util.DefaultBackoffResetDuration {
					backoff.Reset()
				}
				wait := backoff.Next()
				log.Errorf("cmd: %v run error: %v, retry after: %v", maskedCmd, err, wait)

				if !util.SleepWithContext(gr.ctx, wait) {
					return
				}
			}
		}(cmd, clients[i], i)
	}

	gr.wg.Wait()

	log.Infof("stopping ssh tunnel to frps")
	return nil
}

func (gr *GoSSHRun) Close() error {
	// Cancel context first to prevent reconnects, then close active tunnels.
	gr.cancelFunc()

	gr.mu.Lock()
	defer gr.mu.Unlock()

	for _, tc := range gr.tcs {
		tc.Close()
	}
	return nil
}
