VERSION ?= 0.1.0
GO      ?= go
LDFLAGS := -s -w -X main.version=$(VERSION)
TARGETS := linux/amd64 linux/arm64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: build test vet cross clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o gputop ./cmd/gputop

test:
	$(GO) vet ./...
	$(GO) test ./...

# vet for every target as well: most of the platform glue only compiles there.
vet:
	@for t in $(TARGETS); do \
		echo "vet $$t"; \
		GOOS=$${t%/*} GOARCH=$${t#*/} CGO_ENABLED=0 $(GO) vet ./... || exit 1; \
	done

cross:
	@mkdir -p dist
	@for t in $(TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; ext=; \
		if [ $$os = windows ]; then ext=.exe; fi; \
		echo "build $$t"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" \
			-o dist/gputop-$$os-$$arch$$ext ./cmd/gputop || exit 1; \
	done

clean:
	rm -rf gputop gputop.exe dist
