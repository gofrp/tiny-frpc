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

	wg *sync.WaitGroup
	mu *sync.RWMutex

	tcs        map[int]*gssh.TunnelClient
	ctx        context.Context
	cancelFunc context.CancelFunc
}

func NewRunner(commonCfg *v1.ClientCommonConfig, pxyCfg []v1.ProxyConfigurer, vCfg []v1.VisitorConfigurer) (*GoSSHRun, error) {
	log.Infof("init go ssh runner")

	ctx, cancelFunc := context.WithCancel(context.Background())

	return &GoSSHRun{
		commonCfg: commonCfg,
		pxyCfg:    pxyCfg,
		vCfg:      vCfg,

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

	log.Infof("proxy total len: %v", len(params))

	// 启动前先初始化客户端，私钥缺失等本地致命错误直接快速失败
	clients := make([]*gssh.TunnelClient, len(params))
	for i, cmd := range params {
		tc, err := gssh.NewTunnelClient(cmd.LocalAddr, cmd.ServerAddr, cmd.SSHExtraCmd)
		if err != nil {
			return fmt.Errorf("new ssh tunnel client error: %w", err)
		}
		clients[i] = tc
	}

	// 持锁校验 ctx 状态并注册客户端，避免与 Close 并发竞争导致无法退出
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

			// 断线指数退避重连，收到关闭上下文信号后立即退出
			for gr.ctx.Err() == nil {
				startTime := time.Now()
				log.Infof("start to run local: %v, server: %v, cmd: %v", cmd.LocalAddr, cmd.ServerAddr, maskedCmd)

				err := tc.StartContext(gr.ctx)
				if gr.ctx.Err() != nil {
					return
				}

				if time.Since(startTime) >= util.DefaultBackoffResetDuration {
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
	// 先取消上下文阻止后续启动或重连，再关闭所有活跃隧道
	gr.cancelFunc()

	gr.mu.Lock()
	defer gr.mu.Unlock()

	for _, tc := range gr.tcs {
		tc.Close()
	}
	return nil
}
