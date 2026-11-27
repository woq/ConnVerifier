GO ?= go
LDFLAGS := -s -w
TARGETS := linux/amd64 linux/arm64 windows/amd64

.PHONY: build release clean

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/server server.go
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/client client.go

release:
	@set -eu; \
	for target in $(TARGETS); do \
		os=$${target%/*}; arch=$${target#*/}; \
		ext=""; [ "$$os" = "windows" ] && ext=".exe"; \
		out="dist/connverifier-$$os-$$arch"; \
		mkdir -p "$$out"; \
		echo "building $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o "$$out/server$$ext" server.go; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o "$$out/client$$ext" client.go; \
		tar -C dist -czf "dist/connverifier-$$os-$$arch.tar.gz" "connverifier-$$os-$$arch"; \
	done

clean:
	rm -rf bin dist
