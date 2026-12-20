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
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// DefaultBackoffInitial is the initial reconnect backoff duration.
	DefaultBackoffInitial = time.Second
	// DefaultBackoffMax is the maximum reconnect backoff duration.
	DefaultBackoffMax = 30 * time.Second
	// DefaultBackoffResetDuration resets backoff after a tunnel stays up this long.
	DefaultBackoffResetDuration = 10 * time.Second
	// TunnelReadyMarker is the banner frps writes to SSH stdout once a proxy is running.
	TunnelReadyMarker = "frp (via SSH)"
)

// sensitiveJSONKeys lists config JSON fields redacted in logs.
var sensitiveJSONKeys = map[string]struct{}{
	"token":        {},
	"httpPassword": {},
	"secretKey":    {},
}

// sensitiveCmdFlags lists CLI flags whose values are redacted in logs.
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

// JSONEncodeMasked marshals args to JSON with sensitive fields redacted for logging.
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

// MaskSensitiveCmd redacts sensitive flag values in a whitespace-delimited command string.
func MaskSensitiveCmd(cmd string) string {
	var b strings.Builder
	b.Grow(len(cmd))

	maskNext := false
	i := 0
	for i < len(cmd) {
		// Preserve original whitespace separators.
		if cmd[i] == ' ' || cmd[i] == '\t' || cmd[i] == '\n' || cmd[i] == '\r' {
			b.WriteByte(cmd[i])
			i++
			continue
		}

		// frps splits SSH exec payloads on literal whitespace without shell unquoting.
		start := i
		for i < len(cmd) && cmd[i] != ' ' && cmd[i] != '\t' && cmd[i] != '\n' && cmd[i] != '\r' {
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

// MaskSensitiveArgs returns a copy of args with sensitive flag values redacted.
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
		// Handle an embedded remote command string passed as a single argument.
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

// Backoff implements exponential backoff for tunnel reconnects.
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

// Next returns the current backoff duration and doubles it up to max.
func (b *Backoff) Next() time.Duration {
	d := b.current
	next := b.current * 2
	if next > b.max || next <= 0 {
		next = b.max
	}
	b.current = next
	return d
}

// Reset restores the backoff duration to its initial value.
func (b *Backoff) Reset() {
	b.current = b.initial
}

// SleepWithContext sleeps for d or returns false early if ctx is canceled.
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

// TunnelReadyWriter forwards writes to dst and fires onEstablished once frps emits TunnelReadyMarker.
type TunnelReadyWriter struct {
	mu            sync.Mutex
	dst           io.Writer
	onEstablished func()
	established   bool
	tail          string
}

func NewTunnelReadyWriter(dst io.Writer, onEstablished func()) *TunnelReadyWriter {
	return &TunnelReadyWriter{
		dst:           dst,
		onEstablished: onEstablished,
	}
}

func (w *TunnelReadyWriter) Write(p []byte) (int, error) {
	n := len(p)
	var err error
	if w.dst != nil {
		n, err = w.dst.Write(p)
	}
	if w.onEstablished != nil && len(p) > 0 {
		w.observe(string(p))
	}
	return n, err
}

func (w *TunnelReadyWriter) observe(chunk string) {
	w.mu.Lock()
	if w.established {
		w.mu.Unlock()
		return
	}
	combined := w.tail + chunk
	if strings.Contains(combined, TunnelReadyMarker) {
		w.established = true
		w.tail = ""
		fn := w.onEstablished
		w.mu.Unlock()
		fn()
		return
	}
	maxTail := len(TunnelReadyMarker) - 1
	if len(combined) > maxTail {
		w.tail = combined[len(combined)-maxTail:]
	} else {
		w.tail = combined
	}
	w.mu.Unlock()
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
