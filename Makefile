.PHONY: web build test e2e clean

web:
	npm ci
	npm run build

build: web
	go build ./...
	go build -o bin/localpr ./cmd/localpr

test: web
	go test ./...
	npm run tsc
	npm test

e2e: build
	npx playwright test

clean:
	rm -rf bin internal/web/dist node_modules
