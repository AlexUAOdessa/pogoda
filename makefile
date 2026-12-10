# Сборка и упаковка по платформам. Запускайте из корня проекта.
# make build-windows / make pack-build-windows
# make build-linux   / make pack-build-linux
# make build-mac     / make pack-build-mac
GO ?= go

.PHONY: all build build-linux build-windows build-mac build-mac-arm64 test vet clean pack-linux pack-windows pack-mac pack-mac-arm64 pack-build-linux pack-build-windows pack-build-mac

all: build

build:
	$(GO) run ./cmd/build

build-linux:
	$(GO) run ./cmd/build -os linux -arch amd64

build-windows:
	$(GO) run ./cmd/build -os windows -arch amd64

build-mac:
	$(GO) run ./cmd/build -os darwin -arch amd64

build-mac-arm64:
	$(GO) run ./cmd/build -os darwin -arch arm64

pack-linux:
	$(GO) run ./cmd/build -os linux -arch amd64 -zip

pack-windows:
	$(GO) run ./cmd/build -os windows -arch amd64 -zip

pack-mac:
	$(GO) run ./cmd/build -os darwin -arch amd64 -zip

pack-mac-arm64:
	$(GO) run ./cmd/build -os darwin -arch arm64 -zip

pack-build-linux: pack-linux
pack-build-windows: pack-windows
pack-build-mac: pack-mac

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

clean:
	$(GO) run ./cmd/build -clean
