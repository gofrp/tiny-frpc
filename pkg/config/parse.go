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

package config

import (
	"fmt"
	"net"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	v1 "github.com/gofrp/tiny-frpc/pkg/config/v1"
	"github.com/gofrp/tiny-frpc/pkg/util/log"
)

type GoSSHParam struct {
	LocalAddr   string
	ServerAddr  string
	SSHExtraCmd string
}

// NativeSSHParam holds the native ssh executable name and argument slice.
type NativeSSHParam struct {
	Name string
	Args []string
}

func ParseFRPCConfigToGoSSHParam(
	cfg *v1.ClientCommonConfig,
	proxyCfgs []v1.ProxyConfigurer,
	visitorCfgs []v1.VisitorConfigurer,
) ([]GoSSHParam, error) {
	res := make([]GoSSHParam, 0, len(proxyCfgs))

	for _, pv := range proxyCfgs {
		switch pv.GetProxyType() {
		case v1.ProxyTypeTCP, v1.ProxyTypeHTTP, v1.ProxyTypeHTTPS, v1.ProxyTypeTCPMUX, v1.ProxyTypeSTCP:
			extraCmd, err := genSSHExtraCmd(*cfg, pv)
			if err != nil {
				return nil, err
			}
			res = append(res, GoSSHParam{
				LocalAddr:   pv.GetLocalServerAddr(),
				ServerAddr:  net.JoinHostPort(cfg.ServerAddr, strconv.Itoa(cfg.ServerPort)),
				SSHExtraCmd: extraCmd,
			})
		default:
			return nil, fmt.Errorf("invalid proxy type: %s", pv.GetProxyType())
		}
	}

	return res, nil
}

// ParseFRPCConfigToSSHArgs parses frpc config into native ssh argument slices.
func ParseFRPCConfigToSSHArgs(
	cfg *v1.ClientCommonConfig,
	proxyCfgs []v1.ProxyConfigurer,
	visitorCfgs []v1.VisitorConfigurer,
) ([]NativeSSHParam, error) {
	res := make([]NativeSSHParam, 0, len(proxyCfgs))

	for _, pv := range proxyCfgs {
		switch pv.GetProxyType() {
		case v1.ProxyTypeTCP, v1.ProxyTypeHTTP, v1.ProxyTypeHTTPS, v1.ProxyTypeTCPMUX, v1.ProxyTypeSTCP:
			param, err := genSSHArgs(*cfg, pv)
			if err != nil {
				return nil, err
			}
			res = append(res, param)
		default:
			return nil, fmt.Errorf("invalid proxy type: %s", pv.GetProxyType())
		}
	}

	return res, nil
}

// ParseFRPCConfigToSSHCmd parse standard frpc config to standard ssh commands
func ParseFRPCConfigToSSHCmd(
	cfg *v1.ClientCommonConfig,
	proxyCfgs []v1.ProxyConfigurer,
	visitorCfgs []v1.VisitorConfigurer,
) ([]string, error) {
	params, err := ParseFRPCConfigToSSHArgs(cfg, proxyCfgs, visitorCfgs)
	if err != nil {
		return nil, err
	}

	res := make([]string, 0, len(params))
	for _, p := range params {
		res = append(res, strings.TrimSpace(p.Name+" "+strings.Join(p.Args, " ")))
	}
	return res, nil
}

func genSSHArgs(c v1.ClientCommonConfig, pc v1.ProxyConfigurer) (NativeSSHParam, error) {
	if containsWhitespace(c.ServerAddr) {
		return NativeSSHParam{}, fmt.Errorf("serverAddr must not contain whitespace: %q", c.ServerAddr)
	}
	extraCmd, err := genSSHExtraCmd(c, pc)
	if err != nil {
		return NativeSSHParam{}, err
	}

	// Enable OpenSSH connect timeout, keepalive, and fail-on-forward-error so the reconnect loop can recover.
	return NativeSSHParam{
		Name: "ssh",
		Args: []string{
			"-o", "ConnectTimeout=10",
			"-o", "ServerAliveInterval=30",
			"-o", "ServerAliveCountMax=3",
			"-o", "ExitOnForwardFailure=yes",
			"-p", strconv.Itoa(c.ServerPort),
			"-R", fmt.Sprintf(":80:%s", pc.GetLocalServerAddr()),
			fmt.Sprintf("v0@%s", c.ServerAddr),
			extraCmd,
		},
	}, nil
}

func genSSHExtraCmd(c v1.ClientCommonConfig, pc v1.ProxyConfigurer) (string, error) {
	proxyCmd, err := genProxyCmd(pc)
	if err != nil {
		return "", err
	}
	authCmd, err := genAuthCmd(c)
	if err != nil {
		return "", err
	}

	parts := make([]string, 0, 3)
	parts = append(parts, genProxyTypeCmd(pc))
	if proxyCmd != "" {
		parts = append(parts, proxyCmd)
	}
	if authCmd != "" {
		parts = append(parts, authCmd)
	}
	return strings.Join(parts, " "), nil
}

func genProxyTypeCmd(pc v1.ProxyConfigurer) string {
	return string(pc.GetProxyType())
}

func genProxyCmd(pc v1.ProxyConfigurer) (string, error) {
	np := v1.NewProxy{}
	pc.MarshalToMsg(&np)

	if len(np.Metas) > 0 {
		log.Warnf("proxy: %v, metadatas is not supported in ssh tunnel mode, ignored", np.ProxyName)
	}
	if len(np.Headers) > 0 {
		log.Warnf("proxy: %v, requestHeaders is not supported in ssh tunnel mode, ignored", np.ProxyName)
	}
	if np.RouteByHTTPUser != "" {
		log.Warnf("proxy: %v, routeByHTTPUser is not supported in ssh tunnel mode, ignored", np.ProxyName)
	}

	args := make([]string, 0)
	t := reflect.TypeOf(np)
	v := reflect.ValueOf(np)
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		flagName := field.Tag.Get("flag")
		if flagName == "" {
			continue
		}
		value := v.Field(i)
		if value.IsZero() {
			continue
		}
		valStr := fmt.Sprintf("%v", value.Interface())
		// frps splits the SSH exec payload on spaces without shell unquoting, so whitespace values cannot be represented.
		if containsWhitespace(valStr) {
			return "", fmt.Errorf("proxy %s: flag --%s value must not contain whitespace in ssh tunnel mode", np.ProxyName, flagName)
		}
		args = append(args, "--"+flagName, valStr)
	}

	return strings.Join(args, " "), nil
}

func genAuthCmd(c v1.ClientCommonConfig) (string, error) {
	args := make([]string, 0, 4)

	if c.User != "" {
		if containsWhitespace(c.User) {
			return "", fmt.Errorf("user must not contain whitespace in ssh tunnel mode")
		}
		args = append(args, "--user", c.User)
	}
	if c.Auth.Method != "" && c.Auth.Token != "" {
		if containsWhitespace(c.Auth.Token) {
			return "", fmt.Errorf("auth.token must not contain whitespace in ssh tunnel mode")
		}
		args = append(args, "--token", c.Auth.Token)
	}
	return strings.Join(args, " "), nil
}

func containsWhitespace(s string) bool {
	return strings.IndexFunc(s, unicode.IsSpace) >= 0
}
