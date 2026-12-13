.PHONY: run test fmt-check build generate-openapi check-openapi release release-full
run:
	go run ./cmd/server

web-dev:
	pnpm --dir web run dev
	
web-build:
	pnpm --dir web run build

test:
	go test ./...

fmt-check:
	@test -z "$$(gofmt -l $$(find . -name '*.go' -type f))" || (echo 'Run gofmt -w on Go files' && exit 1)

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -o bin/viorka-server ./cmd/server
	CGO_ENABLED=0 go build -trimpath -o bin/viorka-relay-probe ./cmd/relay-probe

generate-openapi:
	go run ./cmd/openapi

check-openapi:
	go run ./cmd/openapi -check

release:
	python3 scripts/release.py

release-full:
	python3 scripts/release.py --full
