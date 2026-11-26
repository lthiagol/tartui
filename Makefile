# tartui build and test targets. Run `make help` for the list.

BIN      := bin/tartui
PKG      := ./...
PREFIX   ?= /usr/local
GO       ?= go

.PHONY: all build run mock install uninstall test smoke cover vet fmt fmt-check check tidy clean help

all: build ## Build the binary (default)

build: ## Build bin/tartui
	@mkdir -p bin
	$(GO) build -o $(BIN) .

run: build ## Build and open the picker
	./$(BIN)

# Runs the TUI against smoke/fake-tart.sh. Everything lives under $(MOCK_DIR)
# (HOME included), so no real VM or setting is touched. Start, stop, suspend
# and profile changes only change files there. The host totals are set to a
# 10 CPU, 32 GiB Mac, since Linux has no sysctl totals.
MOCK_DIR ?= .mock
# Absolute, so MOCK_DIR may be relative or absolute.
MOCK     := $(abspath $(MOCK_DIR))
mock: build ## Run the TUI against the fake tart (state in $(MOCK_DIR)/)
	@mkdir -p $(MOCK)/state $(MOCK)/home $(MOCK)/tart-home/vms/Ed $(MOCK)/tart-home/vms/Edd $(MOCK)/tart-home/vms/Eddy
	@cp smoke/fake-tart.sh $(MOCK)/tart && chmod +x $(MOCK)/tart
	@[ -f $(MOCK)/tart-home/vms/Ed/config.json ] || printf '{"cpuCount":2,"memorySize":4294967296}\n' > $(MOCK)/tart-home/vms/Ed/config.json
	@[ -f $(MOCK)/tart-home/vms/Edd/config.json ] || printf '{"cpuCount":4,"memorySize":6442450944}\n' > $(MOCK)/tart-home/vms/Edd/config.json
	@[ -f $(MOCK)/tart-home/vms/Eddy/config.json ] || printf '{"cpuCount":6,"memorySize":8589934592}\n' > $(MOCK)/tart-home/vms/Eddy/config.json
	@for vm in Ed Edd Eddy; do \
		[ -f $(MOCK)/tart-home/vms/$$vm/disk.img ] || : > $(MOCK)/tart-home/vms/$$vm/disk.img; \
		[ -f $(MOCK)/state/$$vm.state ] || echo stopped > $(MOCK)/state/$$vm.state; \
	done
	TART=$(MOCK)/tart TART_HOME=$(MOCK)/tart-home FAKE_TART_STATE=$(MOCK)/state HOME=$(MOCK)/home TARTUI_HOST_CPUS=10 TARTUI_HOST_MEM_GIB=32 ./$(BIN)

install: build ## Install to $(PREFIX)/bin (sudo make install if needed)
	install -d $(PREFIX)/bin
	install -m 0755 $(BIN) $(PREFIX)/bin/tartui

uninstall: ## Remove the installed binary
	rm -f $(PREFIX)/bin/tartui

test: ## Run unit tests, not smoke/ (no Tart needed)
	$(GO) test -count=1 $$($(GO) list $(PKG) | grep -v '/smoke$$')

smoke: ## Run smoke tests: real binary and client against a scripted fake tart
	$(GO) test -count=1 -v ./smoke/

cover: ## Run tests with a coverage summary
	$(GO) test -count=1 -cover $(PKG)

vet: ## Run go vet
	$(GO) vet $(PKG)

fmt: ## Format the code
	$(GO) fmt $(PKG)

fmt-check: ## Fail if any file is not gofmt-formatted
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "not formatted:"; echo "$$out"; exit 1; fi

check: fmt-check vet test smoke ## Format check, vet, unit and smoke tests (CI entry point)

tidy: ## Tidy go.mod and go.sum
	$(GO) mod tidy

clean: ## Remove build output (bin/)
	rm -rf bin

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*## "} {printf "  %-12s %s\n", $$1, $$2}'
