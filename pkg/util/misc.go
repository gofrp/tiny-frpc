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

package util

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
)

const (
	// 默认重连初始退避时长
	DefaultBackoffInitial = time.Second
	// 默认重连最大退避时长
	DefaultBackoffMax = 30 * time.Second
	// 连接稳定运行超过该时长后重置退避
	DefaultBackoffResetDuration = 10 * time.Second
)

// sensitiveJSONKeys 日志打印时需要脱敏的配置字段
var sensitiveJSONKeys = map[string]struct{}{
	"token":        {},
	"httpPassword": {},
	"secretKey":    {},
}

// sensitiveCmdFlags 命令行日志中需要脱敏的参数名
var sensitiveCmdFlags = map[string]struct{}{
	"--token":    {},
	"--http-pwd": {},
	"--sk":       {},
}

func JSONEncode(args interface{}) string {
	buf, err := json.Marshal(args)
	if err != nil {
		return fmt.Sprintf("args: %v, error: %v", args, err)
	}
	return string(buf)
}

// JSONEncodeMasked 将对象序列化为 JSON 并脱敏敏感字段，用于安全打印配置日志
func JSONEncodeMasked(args interface{}) string {
	buf, err := json.Marshal(args)
	if err != nil {
		return fmt.Sprintf("marshal error: %v", err)
	}

	decoder := json.NewDecoder(bytes.NewReader(buf))
	decoder.UseNumber()
	var data interface{}
	if err := decoder.Decode(&data); err != nil {
		return fmt.Sprintf("decode error: %v", err)
	}

	maskSensitiveValue(data)

	masked, err := json.Marshal(data)
	if err != nil {
		return fmt.Sprintf("marshal error: %v", err)
	}
	return string(masked)
}

func maskSensitiveValue(v interface{}) {
	switch val := v.(type) {
	case map[string]interface{}:
		for k, item := range val {
			if _, ok := sensitiveJSONKeys[k]; ok {
				if s, isStr := item.(string); isStr && s != "" {
					val[k] = "***"
					continue
				}
			}
			maskSensitiveValue(item)
		}
	case []interface{}:
		for _, item := range val {
			maskSensitiveValue(item)
		}
	}
}

// MaskSensitiveCmd 脱敏单行命令字符串中的敏感参数值（支持单双引号及 --flag=value 形式）
func MaskSensitiveCmd(cmd string) string {
	var b strings.Builder
	b.Grow(len(cmd))

	maskNext := false
	i := 0
	for i < len(cmd) {
		// 保留原始空白分隔符
		if cmd[i] == ' ' || cmd[i] == '\t' || cmd[i] == '\n' || cmd[i] == '\r' {
			b.WriteByte(cmd[i])
			i++
			continue
		}

		// 读取一个完整参数 token（兼容单引号、双引号和反斜杠转义）
		start := i
		inSingle := false
		inDouble := false
		for i < len(cmd) {
			ch := cmd[i]
			if inSingle {
				if ch == '\'' {
					inSingle = false
				}
				i++
				continue
			}
			if inDouble {
				if ch == '\\' && i+1 < len(cmd) {
					i += 2
					continue
				}
				if ch == '"' {
					inDouble = false
				}
				i++
				continue
			}
			if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
				break
			}
			if ch == '\'' {
				inSingle = true
				i++
				continue
			}
			if ch == '"' {
				inDouble = true
				i++
				continue
			}
			if ch == '\\' && i+1 < len(cmd) {
				i += 2
				continue
			}
			i++
		}

		token := cmd[start:i]
		if maskNext {
			b.WriteString("***")
			maskNext = false
			continue
		}
		if _, ok := sensitiveCmdFlags[token]; ok {
			b.WriteString(token)
			maskNext = true
			continue
		}
		if masked, ok := maskInlineFlagToken(token); ok {
			b.WriteString(masked)
			continue
		}
		b.WriteString(token)
	}
	return b.String()
}

// MaskSensitiveArgs 脱敏参数切片中的敏感参数值，不修改原切片
func MaskSensitiveArgs(args []string) []string {
	res := make([]string, len(args))
	maskNext := false
	for i, arg := range args {
		if maskNext {
			res[i] = "***"
			maskNext = false
			continue
		}
		if _, ok := sensitiveCmdFlags[arg]; ok {
			res[i] = arg
			maskNext = true
			continue
		}
		if masked, ok := maskInlineFlagToken(arg); ok {
			res[i] = masked
			continue
		}
		// 兼容作为单个参数传入的远端完整命令字符串
		res[i] = MaskSensitiveCmd(arg)
	}
	return res
}

func maskInlineFlagToken(token string) (string, bool) {
	for flag := range sensitiveCmdFlags {
		prefix := flag + "="
		if strings.HasPrefix(token, prefix) {
			return prefix + "***", true
		}
	}
	return "", false
}

// Backoff 指数退避控制器，用于隧道断线重连
type Backoff struct {
	initial time.Duration
	max     time.Duration
	current time.Duration
}

func NewBackoff(initial, max time.Duration) *Backoff {
	if initial <= 0 {
		initial = DefaultBackoffInitial
	}
	if max < initial {
		max = initial
	}
	return &Backoff{
		initial: initial,
		max:     max,
		current: initial,
	}
}

// Next 返回当前退避时长并将下一次退避翻倍（不超过上限）
func (b *Backoff) Next() time.Duration {
	d := b.current
	next := b.current * 2
	if next > b.max || next <= 0 {
		next = b.max
	}
	b.current = next
	return d
}

// Reset 将退避时长重置为初始值
func (b *Backoff) Reset() {
	b.current = b.initial
}

// SleepWithContext 按指定时长休眠，若 ctx 取消则立即返回 false
func SleepWithContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func EmptyOr[T comparable](v T, fallback T) T {
	var zero T
	if zero == v {
		return fallback
	}
	return v
}

// IsJSONBuffer scans the provided buffer, looking
// for an open brace indicating this is JSON.
func IsJSONBuffer(buf []byte) bool {
	return hasJSONPrefix(buf)
}

var jsonPrefix = []byte("{")

// hasJSONPrefix returns true if the provided buffer appears to start with
// a JSON open brace.
func hasJSONPrefix(buf []byte) bool {
	return hasPrefix(buf, jsonPrefix)
}

// Return true if the first non-whitespace bytes in buf is
// prefix.
func hasPrefix(buf []byte, prefix []byte) bool {
	trim := bytes.TrimLeftFunc(buf, unicode.IsSpace)
	return bytes.HasPrefix(trim, prefix)
}

func Ternary[T any](condition bool, ifOutput T, elseOutput T) T {
	if condition {
		return ifOutput
	}

	return elseOutput
}
