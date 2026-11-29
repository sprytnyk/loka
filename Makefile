.PHONY: all run build clean check lint test test-large format release docs screens gif

VERSION ?= $(patsubst v%,%,$(shell git describe --tags --always --dirty))
CAPTURE_VERSION ?= $(shell git describe --tags --abbrev=0 2>/dev/null || git describe --always)

all: check

run:
	go run .

build:
	go build -trimpath -ldflags "-X main.version=$(VERSION)" -o dist/loka .

clean:
	$(RM) dist/loka dist/loka_*.tar.gz dist/loka_*.zip dist/SHA256SUMS

check: lint test

# This needs golangci-lint v2. See
# https://golangci-lint.run/docs/welcome/install/
lint:
	golangci-lint run

test:
	go test -race ./...

# Sends a file over 8 GiB, which needs that much free disk space.
test-large:
	LOKA_LARGE_TESTS=1 go test -count=1 -run Over8GiB ./internal/transfer/

format:
	gofmt -w .

release:
	scripts/build-release.sh dist

# Serves the website in docs/ at http://127.0.0.1:8000
docs:
	python3 -m http.server -b 127.0.0.1 -d docs 8000

# Screenshot and demo assets for the README and website (needs Node.js and Chromium).
screens:
	node scripts/capture.mjs "$(CAPTURE_VERSION)"

# Regenerate the screenshots and the animated demos (also needs ffmpeg).
gif:
	node scripts/capture.mjs "$(CAPTURE_VERSION)" --gif
