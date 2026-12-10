
.PHONY: test install

test:
	go vet ./...
	go test ./...


# Install to ~/.local/bin, where umbriel binds and desktop entries call it.
install: test
	GOBIN=$(HOME)/.local/bin go install ./cmd/ctx
