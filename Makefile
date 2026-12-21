.PHONY: build test lint fmt e2e

build:
	CGO_ENABLED=0 go build -trimpath -o claudia ./cmd/claudia

test:
	go test -race ./...
	sh test/install_check.sh

lint:
	golangci-lint run
	shellcheck install.sh test/install_check.sh test/e2e/run.sh
	@# Loads every module, which fails on bad syntax or a missing export. Without a browser
	@# they can't run, so any other error is expected.
	node -e 'import("./web/js/app.js").catch((e) => { if (e instanceof SyntaxError || e.code) throw e; })'

fmt:
	golangci-lint fmt

e2e:
	test/e2e/run.sh
