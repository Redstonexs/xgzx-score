.PHONY: dev-backend dev-frontend build-frontend build test seed clean

dev-backend:
	go run ./cmd/server

dev-frontend:
	cd frontend && pnpm dev

build-frontend:
	cd frontend && pnpm typecheck && pnpm build

build: build-frontend
	go build -o bin/xgzx-score ./cmd/server

test:
	go test -v -race ./...
	go vet ./...
	cd frontend && pnpm typecheck

seed:
	go run ./cmd/server -seed

clean:
	rm -rf bin/
