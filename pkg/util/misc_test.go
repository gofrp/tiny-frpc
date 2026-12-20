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

package util

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestJSONEncode(t *testing.T) {
	tests := []struct {
		name      string
		args      interface{}
		want      string
		wantError bool
	}{
		{
			name: "normal struct",
			args: struct {
				Name string
				Age  int
			}{"John", 30},
			want:      `{"Name":"John","Age":30}`,
			wantError: false,
		},
		{
			name:      "invalid data",
			args:      make(chan int), // channels are not serializable to JSON
			want:      "args: {}, error: json: unsupported type: chan int",
			wantError: true,
		},
		{
			name: "normal map",
			args: map[string]interface{}{
				"hello": "world",
				"age":   25,
			},
			want:      `{"age":25,"hello":"world"}`,
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := JSONEncode(tt.args)
			if (got != tt.want) != tt.wantError {
				t.Errorf("JSONEncode() = %v, want %v", got, tt.want)
			}

			if tt.wantError && !strings.Contains(got, "error") {
				t.Errorf("Expected an error in JSONEncode() for input %v, but got none", tt.args)
			}
		})
	}
}

func TestEmptyOrInt(t *testing.T) {
	tests := []struct {
		value    int
		fallback int
		want     int
	}{
		{0, 10, 10},
		{5, 10, 5},
	}

	for _, tt := range tests {
		if got := EmptyOr(tt.value, tt.fallback); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("EmptyOr<int>() with input '%v': got %v, want %v", tt.value, got, tt.want)
		}
	}
}

func TestEmptyOrString(t *testing.T) {
	tests := []struct {
		value    string
		fallback string
		want     string
	}{
		{"", "fallback", "fallback"},
		{"value", "fallback", "value"},
	}

	for _, tt := range tests {
		if got := EmptyOr(tt.value, tt.fallback); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("EmptyOr<string>() with input '%v': got %v, want %v", tt.value, got, tt.want)
		}
	}
}

func TestEmptyOrBool(t *testing.T) {
	tests := []struct {
		value    bool
		fallback bool
		want     bool
	}{
		{false, true, true},
		{true, false, true},
	}

	for _, tt := range tests {
		if got := EmptyOr(tt.value, tt.fallback); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("EmptyOr<bool>() with input '%v': got %v, want %v", tt.value, got, tt.want)
		}
	}
}

func TestIsJSONBuffer(t *testing.T) {
	tests := []struct {
		buf  []byte
		want bool
	}{
		{[]byte(`{"key": "value"}`), true},
		{[]byte(` `), false},
		{[]byte(`not JSON`), false},
		{[]byte(`   {"key": "value"}`), true},
		{[]byte(`[]`), false},
		{nil, false},
	}

	for _, tt := range tests {
		t.Run(string(tt.buf), func(t *testing.T) {
			if got := IsJSONBuffer(tt.buf); got != tt.want {
				t.Errorf("IsJSONBuffer() = %v, want %v for buf %q", got, tt.want, tt.buf)
			}
		})
	}
}

func TestTernary(t *testing.T) {
	tests := []struct {
		name       string
		condition  bool
		ifOutput   interface{}
		elseOutput interface{}
		want       interface{}
	}{
		{
			name:       "Condition true int",
			condition:  true,
			ifOutput:   1,
			elseOutput: 2,
			want:       1,
		},
		{
			name:       "Condition false int",
			condition:  false,
			ifOutput:   1,
			elseOutput: 2,
			want:       2,
		},
		{
			name:       "Condition true string",
			condition:  true,
			ifOutput:   "TrueValue",
			elseOutput: "FalseValue",
			want:       "TrueValue",
		},
		{
			name:       "Condition false string",
			condition:  false,
			ifOutput:   "TrueValue",
			elseOutput: "FalseValue",
			want:       "FalseValue",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Ternary(tc.condition, tc.ifOutput, tc.elseOutput)
			if got != tc.want {
				t.Errorf("Ternary() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestJSONEncodeMasked(t *testing.T) {
	input := map[string]interface{}{
		"serverAddr": "127.0.0.1",
		"serverPort": 2200,
		"auth": map[string]interface{}{
			"method": "token",
			"token":  "super-secret-token",
		},
		"proxies": []map[string]interface{}{
			{
				"name":         "web",
				"httpPassword": "my-password",
				"secretKey":    "stcp-secret",
			},
			{
				"name":      "empty-secret",
				"secretKey": "",
			},
		},
	}

	got := JSONEncodeMasked(input)
	if strings.Contains(got, "super-secret-token") || strings.Contains(got, "my-password") || strings.Contains(got, "stcp-secret") {
		t.Fatalf("JSONEncodeMasked() leaked secret: %s", got)
	}
	if !strings.Contains(got, `"token":"***"`) || !strings.Contains(got, `"httpPassword":"***"`) || !strings.Contains(got, `"secretKey":"***"`) {
		t.Fatalf("JSONEncodeMasked() did not mask sensitive keys: %s", got)
	}
	if !strings.Contains(got, `"secretKey":""`) {
		t.Fatalf("JSONEncodeMasked() should keep empty secret unchanged: %s", got)
	}
}

func TestMaskSensitiveCmd(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "plain token and http-pwd",
			in:   "http --proxy-name web --http-user admin --http-pwd pass123 --token tok456",
			want: "http --proxy-name web --http-user admin --http-pwd *** --token ***",
		},
		{
			name: "literal unmatched quote and backslash do not bypass masking",
			in:   `tcp --proxy-name john's --remote-port 6000 --token secret`,
			want: `tcp --proxy-name john's --remote-port 6000 --token ***`,
		},
		{
			name: "double quote and backslash in values",
			in:   `http --proxy-name a"b --http-pwd p\w --token t'ok --user alice`,
			want: `http --proxy-name a"b --http-pwd *** --token *** --user alice`,
		},
		{
			name: "inline equals syntax",
			in:   "stcp --proxy-name sec --sk=secret_key --token=tok123",
			want: "stcp --proxy-name sec --sk=*** --token=***",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := MaskSensitiveCmd(tt.in); got != tt.want {
				t.Errorf("MaskSensitiveCmd() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMaskSensitiveArgs(t *testing.T) {
	args := []string{
		"-p", "2200",
		"v0@127.0.0.1",
		"tcp --proxy-name john's --token secret#1",
	}
	got := MaskSensitiveArgs(args)
	if args[3] != "tcp --proxy-name john's --token secret#1" {
		t.Fatalf("MaskSensitiveArgs() mutated original slice")
	}
	if got[3] != "tcp --proxy-name john's --token ***" {
		t.Fatalf("MaskSensitiveArgs() got %q, want masked token", got[3])
	}
}

func TestTunnelReadyWriterDetectsSplitReadyMarkerOnce(t *testing.T) {
	var dst bytes.Buffer
	called := 0
	w := NewTunnelReadyWriter(&dst, func() {
		called++
	})

	if _, err := w.Write([]byte("\nfrp (via ")); err != nil {
		t.Fatalf("Write() unexpected error: %v", err)
	}
	if called != 0 {
		t.Fatalf("onEstablished called prematurely: %d", called)
	}

	if _, err := w.Write([]byte("SSH) (Ctrl+C to quit)\nfrp (via SSH)\n")); err != nil {
		t.Fatalf("Write() unexpected error: %v", err)
	}
	if called != 1 {
		t.Fatalf("onEstablished called %d times, want 1", called)
	}
	if got, want := dst.String(), "\nfrp (via SSH) (Ctrl+C to quit)\nfrp (via SSH)\n"; got != want {
		t.Fatalf("dst = %q, want %q", got, want)
	}
}

func TestBackoffAndSleepWithContext(t *testing.T) {
	b := NewBackoff(100*time.Millisecond, 350*time.Millisecond)
	want := []time.Duration{
		100 * time.Millisecond,
		200 * time.Millisecond,
		350 * time.Millisecond,
		350 * time.Millisecond,
	}
	for i, w := range want {
		if got := b.Next(); got != w {
			t.Fatalf("step %d: Next() = %v, want %v", i, got, w)
		}
	}

	b.Reset()
	if got := b.Next(); got != 100*time.Millisecond {
		t.Fatalf("after Reset(), Next() = %v, want 100ms", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if SleepWithContext(ctx, time.Second) {
		t.Fatalf("SleepWithContext() should return false when ctx is canceled")
	}
}
