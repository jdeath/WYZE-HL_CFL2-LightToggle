LDFLAGS  := -ldflags "-s -w"
GO       := go
# every .go file, at any depth (pkg/tutk/dtls/*.go and pkg/h264/annexb/*.go are
# depth-3: a SOURCES list of only pkg/*/*.go leaves edits there out of the
# dependency check, and make then silently reuses the old binary).
SOURCES  := $(shell find . -name '*.go' | sort)

# CGO_ENABLED=0 is set in every recipe (not left to the environment): the code is
# pure Go, so this makes the result a static binary with no ELF interpreter --
# go2rtc's deps pull in libc when CGO_ENABLED is inherited as 1, and a
# dynamically linked binary will not run in a container that has no glibc/ld.
.PHONY: all tools clean
all: lght lght.exe lght-arm.exe tools

# linux build (run here). "." = the whole module (main.go + pkg/*)
lght: $(SOURCES)
	@CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o lght .

# windows build (cross-compile from here). GOOS/GOARCH are the names go 1.26
# understands; TARGET_OS/TARGET_ARCH are ignored by go 1.26 (they used to select
# the target on the older go in /usr/local/bin), which is why a recipe using them
# silently emitted a linux ELF named lght.exe.
lght.exe: $(SOURCES)
	@GOOS=windows GOARCH=amd64 CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o $@ .

# same thing for a Windows/ARM64 machine
lght-arm.exe: $(SOURCES)
	@GOOS=windows GOARCH=arm64 CGO_ENABLED=0 $(GO) build $(LDFLAGS) -o $@ .

tools:
	@chmod +x light status
	@echo "light/status executable (.sh) - light.bat/status.bat for CMD"

clean:
	@rm -f lght lght.exe lght-arm.exe
	@echo cleaned
