.PHONY: all web server runner runners test check

all: web server runner

web:
	cd web && bun install --frozen-lockfile && bun run build

server:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/crewhatch ./cmd/crewhatch

runner:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/crewhatch-runner ./cmd/crewhatch-runner

# The runner for every system, for the server to hand out.
runners:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o runners/crewhatch-runner-linux-amd64 ./cmd/crewhatch-runner
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o runners/crewhatch-runner-linux-arm64 ./cmd/crewhatch-runner
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o runners/crewhatch-runner-darwin-arm64 ./cmd/crewhatch-runner
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o runners/crewhatch-runner-darwin-amd64 ./cmd/crewhatch-runner
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o runners/crewhatch-runner-windows-amd64.exe ./cmd/crewhatch-runner

# Needs CREWHATCH_TEST_DATABASE, see README.md.
test:
	go test -race ./...

check:
	go vet ./...
	cd web && bun run check
