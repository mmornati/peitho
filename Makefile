.PHONY: build test lint e2e golden fuzz preview

build:
	go build -o peitho ./cmd/peitho

test:
	go test -race ./...

lint:
	golangci-lint run ./...

golden:
	go test ./internal/render -run TestGolden -update

fuzz:
	go test ./internal/deck -run '^$$' -fuzz FuzzParse -fuzztime 30s

e2e:
	cd e2e && npm ci && npx playwright test

preview: build
	./peitho new /tmp/peitho-demo || true
	./peitho themes preview /tmp/peitho-demo/slides.md -o theme-preview
