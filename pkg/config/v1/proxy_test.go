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

package v1

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUnmarshalTypedProxyConfig(t *testing.T) {
	require := require.New(t)
	proxyConfigs := struct {
		Proxies []TypedProxyConfig `json:"proxies,omitempty"`
	}{}

	strs := `{
		"proxies": [
			{
				"type": "tcp",
				"localPort": 22,
				"remotePort": 6000
			},
			{
				"type": "http",
				"localPort": 80,
				"customDomains": ["www.example.com"]
			}
		]
	}`
	err := json.Unmarshal([]byte(strs), &proxyConfigs)
	require.NoError(err)

	require.IsType(&TCPProxyConfig{}, proxyConfigs.Proxies[0].ProxyConfigurer)
	require.IsType(&HTTPProxyConfig{}, proxyConfigs.Proxies[1].ProxyConfigurer)
}

func TestValidateAllClientConfig(t *testing.T) {
	validCommon := func() *ClientCommonConfig {
		c := &ClientCommonConfig{
			ServerAddr: "127.0.0.1",
			ServerPort: 2200,
		}
		c.Complete()
		return c
	}
	validTCP := func() ProxyConfigurer {
		p := &TCPProxyConfig{
			ProxyBaseConfig: ProxyBaseConfig{
				Name: "ssh",
				Type: string(ProxyTypeTCP),
				ProxyBackend: ProxyBackend{
					LocalIP:   "127.0.0.1",
					LocalPort: 22,
				},
			},
			RemotePort: 6000,
		}
		p.Complete("")
		return p
	}

	t.Run("valid config passes", func(t *testing.T) {
		_, err := ValidateAllClientConfig(validCommon(), []ProxyConfigurer{validTCP()}, nil)
		require.NoError(t, err)
	})

	t.Run("oidc auth method is rejected instead of overwritten", func(t *testing.T) {
		c := &ClientCommonConfig{
			ServerAddr: "127.0.0.1",
			ServerPort: 2200,
			Auth:       AuthClientConfig{Method: "oidc"},
		}
		c.Complete()
		require.Equal(t, AuthMethod("oidc"), c.Auth.Method)
		_, err := ValidateAllClientConfig(c, []ProxyConfigurer{validTCP()}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "invalid auth method")
	})

	t.Run("invalid serverPort rejected", func(t *testing.T) {
		c := validCommon()
		c.ServerPort = 70000
		_, err := ValidateAllClientConfig(c, []ProxyConfigurer{validTCP()}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "serverPort")
	})

	t.Run("invalid localPort rejected", func(t *testing.T) {
		p := validTCP().(*TCPProxyConfig)
		p.LocalPort = 0
		_, err := ValidateAllClientConfig(validCommon(), []ProxyConfigurer{p}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "localPort")
	})

	t.Run("remotePort zero allowed but out-of-range rejected", func(t *testing.T) {
		p := validTCP().(*TCPProxyConfig)
		p.RemotePort = 0
		_, err := ValidateAllClientConfig(validCommon(), []ProxyConfigurer{p}, nil)
		require.NoError(t, err)

		p.RemotePort = 65536
		_, err = ValidateAllClientConfig(validCommon(), []ProxyConfigurer{p}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "remotePort")
	})

	t.Run("visitors rejected explicitly", func(t *testing.T) {
		v := &STCPVisitorConfig{
			VisitorBaseConfig: VisitorBaseConfig{
				Name:       "stcp-visitor",
				Type:       string(VisitorTypeSTCP),
				ServerName: "secret_tcp",
				BindPort:   6000,
			},
		}
		_, err := ValidateAllClientConfig(validCommon(), []ProxyConfigurer{validTCP()}, []VisitorConfigurer{v})
		require.Error(t, err)
		require.Contains(t, err.Error(), "visitors are not supported")
	})

	t.Run("empty proxies rejected", func(t *testing.T) {
		_, err := ValidateAllClientConfig(validCommon(), nil, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "no proxies configured")
	})

	t.Run("empty proxy name with user prefix still rejected", func(t *testing.T) {
		p := validTCP().(*TCPProxyConfig)
		p.Name = ""
		p.Complete("alice")
		require.Empty(t, p.Name)
		_, err := ValidateAllClientConfig(validCommon(), []ProxyConfigurer{p}, nil)
		require.Error(t, err)
	})

	t.Run("clientID allowed for single proxy and rejected for multiple proxies", func(t *testing.T) {
		c := validCommon()
		c.ClientID = "edge-01"
		_, err := ValidateAllClientConfig(c, []ProxyConfigurer{validTCP()}, nil)
		require.NoError(t, err)

		p2 := validTCP().(*TCPProxyConfig)
		p2.Name = "ssh-2"
		_, err = ValidateAllClientConfig(c, []ProxyConfigurer{validTCP(), p2}, nil)
		require.Error(t, err)
		require.Contains(t, err.Error(), "clientID")
	})
}
