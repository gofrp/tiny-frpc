export PATH := $(GOPATH)/bin:$(PATH)
LDFLAGS := -s -w

all: fmt build

build: gssh nssh

fmt:
	go fmt ./...

fmt-more:
	gofumpt -l -w .

gci:
	gci write -s standard -s default -s "prefix(github.com/gofrp/tiny-frpc/)" ./

vet:
	go vet ./...

gssh:
	env CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/tiny-frpc ./cmd/frpc

nssh:
	env CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -tags nssh -o bin/tiny-frpc-ssh ./cmd/frpc

check-size:
	@echo "Checking binary sizes..."
	@FRPC_SIZE=$$(wc -c < ./bin/tiny-frpc | tr -d ' '); \
	FRPC_SSH_SIZE=$$(wc -c < ./bin/tiny-frpc-ssh | tr -d ' '); \
	echo "tiny-frpc: $${FRPC_SIZE} bytes, tiny-frpc-ssh: $${FRPC_SSH_SIZE} bytes"; \
	if [ $${FRPC_SSH_SIZE} -gt $${FRPC_SIZE} ]; then \
		echo "Error: tiny-frpc-ssh ($${FRPC_SSH_SIZE} bytes) is larger than tiny-frpc ($${FRPC_SIZE} bytes)"; \
		exit 1; \
	fi; \
	if [ $${FRPC_SIZE} -gt 8388608 ]; then \
		echo "Error: tiny-frpc ($${FRPC_SIZE} bytes) exceeds 8MB limit"; \
		exit 1; \
	fi; \
	if [ $${FRPC_SSH_SIZE} -gt 5242880 ]; then \
		echo "Error: tiny-frpc-ssh ($${FRPC_SSH_SIZE} bytes) exceeds 5MB limit"; \
		exit 1; \
	fi; \
	echo "Binary size check passed"

test: gotest

gotest:
	go test -race -v --cover ./...

alltest: vet gotest
	
clean:
	rm -f ./bin/tiny-frpc
	rm -f ./bin/tiny-frpc-ssh
	rm -rf ./lastversion

env:
	@go version
