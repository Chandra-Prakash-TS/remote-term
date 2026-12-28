BIN ?= $(HOME)/.local/bin

.PHONY: build ui go install dev-ui clean

build: ui go

ui:
	cd ui && npm install && npm run build

go:
	go build -o bin/rt ./cmd/rt

install: build
	mkdir -p $(BIN)
	rm -f $(BIN)/rt && cp bin/rt $(BIN)/rt
	@echo "installed $(BIN)/rt (make sure $(BIN) is on your PATH)"

# Hot-reload UI on :5173 against a running daemon.
dev-ui:
	cd ui && npm run dev -- --host

clean:
	rm -rf bin
