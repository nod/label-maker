# "make" builds for this machine; "make dist" builds for 64-bit PCs and Raspberry Pis.
export CGO_ENABLED = 0
GOFLAGS_RELEASE = -trimpath -ldflags="-s -w"

.PHONY: build dist linux-amd64 linux-arm64 test clean

build:
	go build -o labelprint .

dist: linux-amd64 linux-arm64

linux-amd64 linux-arm64: linux-%:
	GOOS=linux GOARCH=$* go build $(GOFLAGS_RELEASE) -o dist/labelprint-linux-$* .

# The race detector used by the tests needs cgo.
test: export CGO_ENABLED = 1
test:
	./test.sh

clean:
	rm -rf labelprint dist
