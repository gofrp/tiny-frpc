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
	"testing"
)

func TestBufferPool(t *testing.T) {
	bufPool.New = func() interface{} {
		return make([]byte, 512)
	}
	bufPool1k.New = func() interface{} {
		return make([]byte, 1*1024)
	}
	bufPool2k.New = func() interface{} {
		return make([]byte, 2*1024)
	}
	bufPool5k.New = func() interface{} {
		return make([]byte, 5*1024)
	}
	bufPool16k.New = func() interface{} {
		return make([]byte, 16*1024)
	}

	tests := []struct {
		name       string
		size       int
		wantLength int
	}{
		{"Get 16k", 16 * 1024, 16 * 1024},
		{"Get 5k", 5 * 1024, 5 * 1024},
		{"Get 2k", 2 * 1024, 2 * 1024},
		{"Get 1k", 1 * 1024, 1 * 1024},
		{"Get Less than 1k", 512, 512},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := GetBuf(tt.size)
			if len(buf) != tt.wantLength {
				t.Errorf("Got buf length %v, want %v", len(buf), tt.wantLength)
			}
			capacityBefore := cap(buf)
			PutBuf(buf)
			buf2 := GetBuf(tt.size)
			if cap(buf2) != capacityBefore {
				t.Errorf("Buffer capacity changed after put/get, got %v, want %v", cap(buf2), capacityBefore)
			}
		})
	}
}

func TestJoin(t *testing.T) {
	c1 := &MockReadWriteCloser{r: bytes.NewBuffer(make([]byte, 1024)), w: &bytes.Buffer{}}
	c2 := &MockReadWriteCloser{r: bytes.NewBuffer(make([]byte, 1024)), w: &bytes.Buffer{}}

	inCount, outCount := Join(c1, c2)
	if inCount != 1024 || outCount != 1024 {
		t.Fatalf("Transfer failed, got inCount = %d, outCount = %d", inCount, outCount)
	}

	t.Logf("c1 = %v, c2 = %v\n", inCount, outCount)
}

type MockReadWriteCloser struct {
	r *bytes.Buffer
	w *bytes.Buffer
}

func (m *MockReadWriteCloser) Read(p []byte) (int, error) {
	return m.r.Read(p)
}

func (m *MockReadWriteCloser) Write(p []byte) (int, error) {
	return m.w.Write(p)
}

func (m *MockReadWriteCloser) Close() error {
	return nil
}
