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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	v1 "github.com/gofrp/tiny-frpc/pkg/config/v1"
)

func TestRenderWithTemplateNoHTMLEscape(t *testing.T) {
	raw := []byte(`auth.token = "{{ .Envs.TOKEN }}"`)
	out, err := RenderWithTemplate(raw, &Values{
		Envs: map[string]string{
			"TOKEN": "a&b<c>d'e",
		},
	})
	require.NoError(t, err)
	require.Equal(t, `auth.token = "a&b<c>d'e"`, string(out))
}

func TestLoadConfigureInvalidTOMLReturnsError(t *testing.T) {
	var cfg v1.ClientConfig
	require.NotPanics(t, func() {
		err := LoadConfigure([]byte("serverPort = [invalid toml"), &cfg, true)
		require.Error(t, err)
	})

	t.Run("malformed JSON with trailing content rejected", func(t *testing.T) {
		var c v1.ClientConfig
		err := LoadConfigure([]byte(`{"serverPort":2200} garbage`), &c, true)
		require.Error(t, err)
	})

	t.Run("valid JSON object accepted", func(t *testing.T) {
		var c v1.ClientConfig
		err := LoadConfigure([]byte(`{"serverPort":2200}`), &c, true)
		require.NoError(t, err)
		require.Equal(t, 2200, c.ServerPort)
	})
}

func TestParseFRPCConfigToSSHArgsAndGoSSHParam(t *testing.T) {
	common := &v1.ClientCommonConfig{
		User:       "alice",
		ClientID:   "edge-01",
		ServerAddr: "::1",
		ServerPort: 2200,
		Auth: v1.AuthClientConfig{
			Method: v1.AuthMethodToken,
			Token:  "abc#123&x",
		},
	}

	httpProxy := &v1.HTTPProxyConfig{
		ProxyBaseConfig: v1.ProxyBaseConfig{
			Name: "web-01",
			Type: string(v1.ProxyTypeHTTP),
			Metadatas: map[string]string{
				"z":   "last",
				"env": "prod",
			},
			ProxyBackend: v1.ProxyBackend{
				LocalIP:   "::1",
				LocalPort: 8080,
			},
		},
		DomainConfig: v1.DomainConfig{
			CustomDomains: []string{"web.example.com"},
		},
		Locations:       []string{"/", "/api"},
		RouteByHTTPUser: "user1",
		RequestHeaders: v1.HeaderOperations{
			Set: map[string]string{"X-Test": "1"},
		},
	}

	sshParams, err := ParseFRPCConfigToSSHArgs(common, []v1.ProxyConfigurer{httpProxy}, nil)
	require.NoError(t, err)
	require.Len(t, sshParams, 1)
	require.Equal(t, "ssh", sshParams[0].Name)
	require.Contains(t, sshParams[0].Args, "ConnectTimeout=10")
	require.Contains(t, sshParams[0].Args, "ServerAliveInterval=30")
	require.Contains(t, sshParams[0].Args, "ExitOnForwardFailure=yes")
	require.Contains(t, sshParams[0].Args, ":80:[::1]:8080")
	require.Contains(t, sshParams[0].Args, "v0@::1")

	remoteCmd := sshParams[0].Args[len(sshParams[0].Args)-1]
	require.Contains(t, remoteCmd, "--proxy-name web-01")
	require.Contains(t, remoteCmd, "--metadatas env=prod,z=last")
	require.Contains(t, remoteCmd, "--client-id edge-01")
	require.Contains(t, remoteCmd, "--token abc#123&x")
	require.NotContains(t, remoteCmd, "'abc#123&x'")
	require.NotContains(t, remoteCmd, "--route-by-http-user")
	require.NotContains(t, remoteCmd, "--headers")
	require.NotContains(t, remoteCmd, "map[")

	goParams, err := ParseFRPCConfigToGoSSHParam(common, []v1.ProxyConfigurer{httpProxy}, nil)
	require.NoError(t, err)
	require.Len(t, goParams, 1)
	require.Equal(t, "[::1]:8080", goParams[0].LocalAddr)
	require.Equal(t, "[::1]:2200", goParams[0].ServerAddr)
	require.Equal(t, remoteCmd, goParams[0].SSHExtraCmd)
}

func TestParseFRPCConfigValidationEdgeCases(t *testing.T) {
	t.Run("invalid metadata key/value rejected", func(t *testing.T) {
		common := &v1.ClientCommonConfig{ServerAddr: "127.0.0.1", ServerPort: 2200}
		p := &v1.TCPProxyConfig{
			ProxyBaseConfig: v1.ProxyBaseConfig{
				Name:         "ssh",
				Type:         string(v1.ProxyTypeTCP),
				Metadatas:    map[string]string{"bad=key": "v"},
				ProxyBackend: v1.ProxyBackend{LocalIP: "127.0.0.1", LocalPort: 22},
			},
		}
		_, err := ParseFRPCConfigToGoSSHParam(common, []v1.ProxyConfigurer{p}, nil)
		require.Error(t, err)

		p.Metadatas = map[string]string{"k": "a,b"}
		_, err = ParseFRPCConfigToGoSSHParam(common, []v1.ProxyConfigurer{p}, nil)
		require.Error(t, err)
	})

	t.Run("whitespace in clientID rejected", func(t *testing.T) {
		common := &v1.ClientCommonConfig{ServerAddr: "127.0.0.1", ServerPort: 2200, ClientID: "bad id"}
		p := &v1.TCPProxyConfig{
			ProxyBaseConfig: v1.ProxyBaseConfig{
				Name:         "ssh",
				Type:         string(v1.ProxyTypeTCP),
				ProxyBackend: v1.ProxyBackend{LocalIP: "127.0.0.1", LocalPort: 22},
			},
		}
		_, err := ParseFRPCConfigToGoSSHParam(common, []v1.ProxyConfigurer{p}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "clientID")
	})

	t.Run("ApplyKnownHosts prepends strict options and rejects invalid paths", func(t *testing.T) {
		dir := t.TempDir()
		khFile := filepath.Join(dir, "known hosts")
		require.NoError(t, os.WriteFile(khFile, []byte(""), 0o600))

		in := []NativeSSHParam{{Name: "ssh", Args: []string{"-p", "2200", "v0@127.0.0.1", "tcp"}}}
		out, err := ApplyKnownHosts(in, khFile)
		require.NoError(t, err)
		require.Equal(t, []string{
			"-o", "StrictHostKeyChecking=yes",
			"-o", `UserKnownHostsFile="` + khFile + `"`,
			"-p", "2200", "v0@127.0.0.1", "tcp",
		}, out[0].Args)

		_, err = ApplyKnownHosts(in, filepath.Join(dir, "missing"))
		require.Error(t, err)

		_, err = ApplyKnownHosts(in, dir)
		require.Error(t, err)
	})
}

func TestApplyKnownHostsMultipleCommands(t *testing.T) {
	knownHosts := filepath.Join(t.TempDir(), "known_hosts")
	require.NoError(t, os.WriteFile(knownHosts, nil, 0o600))

	in := []NativeSSHParam{
		{Name: "ssh", Args: []string{"-p", "2200", "first"}},
		{Name: "ssh", Args: []string{"-p", "2201", "second"}},
	}
	out, err := ApplyKnownHosts(in, knownHosts)
	require.NoError(t, err)
	require.Equal(t, []NativeSSHParam{
		{Name: "ssh", Args: []string{"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + knownHosts, "-p", "2200", "first"}},
		{Name: "ssh", Args: []string{"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + knownHosts, "-p", "2201", "second"}},
	}, out)
	require.Equal(t, []NativeSSHParam{
		{Name: "ssh", Args: []string{"-p", "2200", "first"}},
		{Name: "ssh", Args: []string{"-p", "2201", "second"}},
	}, in)

	out[0].Args[4] = "changed"
	require.Equal(t, "-p", in[0].Args[0])
}

func TestApplyKnownHostsRejectsUnsafePathCharacters(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
	}{
		{name: "newline", path: "known\nhosts"},
		{name: "carriage return", path: "known\rhosts"},
		{name: "null", path: "known\x00hosts"},
		{name: "quote", path: `known"hosts`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := ApplyKnownHosts([]NativeSSHParam{{Name: "ssh"}}, tt.path)
			require.ErrorContains(t, err, "invalid ssh known_hosts path")
			require.Nil(t, out)
		})
	}
}

func TestParseFRPCConfigRejectsWhitespaceInSSHArgs(t *testing.T) {
	baseProxy := func(name string) []v1.ProxyConfigurer {
		return []v1.ProxyConfigurer{
			&v1.TCPProxyConfig{
				ProxyBaseConfig: v1.ProxyBaseConfig{
					Name: name,
					Type: string(v1.ProxyTypeTCP),
					ProxyBackend: v1.ProxyBackend{
						LocalIP:   "127.0.0.1",
						LocalPort: 22,
					},
				},
				RemotePort: 6000,
			},
		}
	}

	t.Run("whitespace in token rejected", func(t *testing.T) {
		common := &v1.ClientCommonConfig{
			ServerAddr: "127.0.0.1",
			ServerPort: 2200,
			Auth:       v1.AuthClientConfig{Method: v1.AuthMethodToken, Token: "bad token"},
		}
		_, err := ParseFRPCConfigToGoSSHParam(common, baseProxy("ssh"), nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "auth.token")
	})

	t.Run("whitespace in proxy name rejected", func(t *testing.T) {
		common := &v1.ClientCommonConfig{
			ServerAddr: "127.0.0.1",
			ServerPort: 2200,
		}
		_, err := ParseFRPCConfigToSSHArgs(common, baseProxy("my ssh"), nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "proxy-name")
	})
}

type fakeUnsupportedProxy struct {
	v1.ProxyBaseConfig
}

func (f *fakeUnsupportedProxy) MarshalToMsg(*v1.NewProxy) {}
func (f *fakeUnsupportedProxy) GetLocalServerAddr() string {
	return "127.0.0.1:80"
}
func (f *fakeUnsupportedProxy) GetProxyType() v1.ProxyType {
	return v1.ProxyType("udp")
}

func TestParseFRPCConfigInvalidProxyTypeReturnsError(t *testing.T) {
	common := &v1.ClientCommonConfig{ServerAddr: "127.0.0.1", ServerPort: 2200}
	proxies := []v1.ProxyConfigurer{&fakeUnsupportedProxy{}}

	require.NotPanics(t, func() {
		_, err := ParseFRPCConfigToGoSSHParam(common, proxies, nil)
		require.Error(t, err)
	})

	require.NotPanics(t, func() {
		_, err := ParseFRPCConfigToSSHArgs(common, proxies, nil)
		require.Error(t, err)
	})
}
