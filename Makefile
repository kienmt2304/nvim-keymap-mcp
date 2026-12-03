BINARY := bin/nvim-keymap

.PHONY: build test install clean

build:
	go build -o $(BINARY) ./cmd/nvim-keymap

test:
	go test -v -race ./...

install:
	go install ./cmd/nvim-keymap

clean:
	rm -rf bin/
