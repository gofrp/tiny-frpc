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
			res = append(res, GoSSHParam{
				LocalAddr:   pv.GetLocalServerAddr(),
				ServerAddr:  net.JoinHostPort(cfg.ServerAddr, strconv.Itoa(cfg.ServerPort)),
				SSHExtraCmd: genSSHExtraCmd(*cfg, pv),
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
			res = append(res, genSSHArgs(*cfg, pv))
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

func genSSHArgs(c v1.ClientCommonConfig, pc v1.ProxyConfigurer) NativeSSHParam {
	// Enable OpenSSH keepalive and fail-on-forward-error so the reconnect loop can recover.
	return NativeSSHParam{
		Name: "ssh",
		Args: []string{
			"-o", "ServerAliveInterval=30",
			"-o", "ServerAliveCountMax=3",
			"-o", "ExitOnForwardFailure=yes",
			"-p", strconv.Itoa(c.ServerPort),
			"-R", fmt.Sprintf(":80:%s", pc.GetLocalServerAddr()),
			fmt.Sprintf("v0@%s", c.ServerAddr),
			genSSHExtraCmd(c, pc),
		},
	}
}

func genSSHExtraCmd(c v1.ClientCommonConfig, pc v1.ProxyConfigurer) string {
	parts := make([]string, 0, 3)
	parts = append(parts, genProxyTypeCmd(pc))
	if proxyCmd := genProxyCmd(pc); proxyCmd != "" {
		parts = append(parts, proxyCmd)
	}
	if authCmd := genAuthCmd(c); authCmd != "" {
		parts = append(parts, authCmd)
	}
	return strings.Join(parts, " ")
}

func genProxyTypeCmd(pc v1.ProxyConfigurer) string {
	return string(pc.GetProxyType())
}

func genProxyCmd(pc v1.ProxyConfigurer) string {
	np := v1.NewProxy{}
	pc.MarshalToMsg(&np)

	if len(np.Metas) > 0 {
		log.Warnf("proxy: %v, metadatas is not supported in ssh tunnel mode, ignored", np.ProxyName)
	}
	if len(np.Headers) > 0 {
		log.Warnf("proxy: %v, requestHeaders is not supported in ssh tunnel mode, ignored", np.ProxyName)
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
		args = append(args, "--"+flagName, quoteSSHArg(fmt.Sprintf("%v", value.Interface())))
	}

	return strings.Join(args, " ")
}

func genAuthCmd(c v1.ClientCommonConfig) string {
	args := make([]string, 0, 4)

	if c.User != "" {
		args = append(args, "--user", quoteSSHArg(c.User))
	}
	if c.Auth.Method != "" && c.Auth.Token != "" {
		args = append(args, "--token", quoteSSHArg(c.Auth.Token))
	}
	return strings.Join(args, " ")
}

// quoteSSHArg single-quotes arguments containing whitespace or shlex-special characters.
func quoteSSHArg(s string) string {
	if s == "" {
		return "''"
	}
	needQuote := false
	for _, r := range s {
		if unicode.IsSpace(r) || r == '\'' || r == '"' || r == '\\' || r == '#' {
			needQuote = true
			break
		}
	}
	if !needQuote {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
