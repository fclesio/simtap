VERSION ?= 0.1.0
LDFLAGS = -s -w -buildid= -X main.Version=$(VERSION)
GOBUILD = CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)"
# released binaries are built with this Go: a patch release without known vulnerabilities (govulncheck)
RELEASE_GO = go1.27.5
DOCS    = README.md TRUST.md LICENSE NOTICE THIRD_PARTY_NOTICES.md

.PHONY: test release check-release pc

# bin/simtap.exe: the Windows build that travels to the game PC through git (a plain file, no LFS)
pc: test
	@mkdir -p bin
	GOOS=windows GOARCH=amd64 $(GOBUILD) -o bin/simtap.exe ./cmd/simtap
	@shasum -a 256 bin/simtap.exe

test:
	go vet ./...
	GOOS=windows go vet ./...
	go test -race -p 1 ./...  # one package at a time: only one SimTap runs on a PC

# dist/: one zip per Windows architecture, Mac and Linux builds for read/listen, and SHA256SUMS
release: export GOTOOLCHAIN = $(RELEASE_GO)
release: test
	@mkdir -p dist
	@for arch in amd64 arm64; do \
		d=dist/simtap-$(VERSION)-windows-$$arch; mkdir -p $$d; \
		GOOS=windows GOARCH=$$arch $(GOBUILD) -o $$d/simtap.exe ./cmd/simtap || exit 1; \
		cp $(DOCS) $$d/; (cd dist && zip -qrX simtap-$(VERSION)-windows-$$arch.zip simtap-$(VERSION)-windows-$$arch); \
	done
	@for t in darwin/arm64 darwin/amd64 linux/amd64; do \
		os=$${t%/*}; arch=$${t#*/}; \
		GOOS=$$os GOARCH=$$arch $(GOBUILD) -o dist/simtap-$(VERSION)-$$os-$$arch ./cmd/simtap || exit 1; \
	done
	@$(MAKE) --no-print-directory check-release
	@cd dist && shasum -a 256 *.zip simtap-$(VERSION)-darwin-* simtap-$(VERSION)-linux-* > SHA256SUMS && cat SHA256SUMS

# no home folders, user names or build paths in the binaries
check-release:
	@for f in dist/*/simtap.exe dist/simtap-$(VERSION)-darwin-* dist/simtap-$(VERSION)-linux-*; do \
		if strings "$$f" | grep -E '/Users/|/home/|C:\\Users\\|go-build' >/dev/null; then \
			echo "personal path in $$f"; exit 1; fi; \
	done; echo "check-release: clean"
