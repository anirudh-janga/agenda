PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

.PHONY: build install uninstall test

build:
	CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o agenda .

# Replaces the binary in one step, so a running agenda keeps working.
install: build
	@mkdir -p "$(DESTDIR)$(BINDIR)"
	@cp agenda "$(DESTDIR)$(BINDIR)/.agenda.new"
	@mv -f "$(DESTDIR)$(BINDIR)/.agenda.new" "$(DESTDIR)$(BINDIR)/agenda"
	@echo "Installed $(DESTDIR)$(BINDIR)/agenda"
	@case ":$$PATH:" in *":$(BINDIR):"*) ;; \
		*) echo "Add $(BINDIR) to your PATH to run it as \"agenda\"." ;; esac
	@echo "Next: \"agenda init\" to set up, then \"agenda serve\"."

# Leaves the config and the database alone.
uninstall:
	rm -f "$(DESTDIR)$(BINDIR)/agenda"

test:
	go test -race ./...
