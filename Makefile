# Auricle build and install orchestration.
#
#   make            build the daemon
#   make test       vet + unit tests (race detector on)
#   make install-v2 native GPUI client, agent, daemon and GTK fallback
#   make install    install GTK and daemon for the current user (PREFIX=~/.local)
#   sudo make install PREFIX=/usr    system-wide install
#   make enable     enable + start the background service (user scope)
#   make deb        build a Debian package under build/
#   make uninstall  remove an installed copy

PREFIX      ?= $(HOME)/.local
BINDIR       = $(PREFIX)/bin
SHAREDIR     = $(PREFIX)/share
APP_ID       = dev.auricle.Auricle
VERSION      = 2.2.0
DEB_VERSION  = $(subst -alpha.,~alpha,$(VERSION))
GO          ?= go

# User units live in different places for user-local vs system installs.
ifeq ($(PREFIX),/usr)
SYSTEMD_USER_DIR = /usr/lib/systemd/user
else
SYSTEMD_USER_DIR = $(SHAREDIR)/systemd/user
endif

.PHONY: all build test lint install uninstall enable disable deb clean icons

all: build

# GOARCH is overridable so the package can be built for another architecture.
# No cgo anywhere in the daemon, so cross-compiling needs no toolchain beyond
# Go itself -- which is why arm64 works at all.
GOARCH_HOST := $(shell $(GO) env GOHOSTARCH)
GOARCH      ?= $(GOARCH_HOST)
GO_BIN      = bin$(if $(filter-out $(GOARCH_HOST),$(GOARCH)),/$(GOARCH))

build:
	CGO_ENABLED=0 GOARCH=$(GOARCH) \
	    $(GO) build -trimpath -ldflags "-s -w" -o $(GO_BIN)/auricled ./cmd/auricled

# Convenience: build a package for 64-bit ARM (Raspberry Pi, Asahi, arm64 VMs).
deb-arm64:
	$(MAKE) deb GOARCH=arm64

test:
	$(GO) vet ./...
	$(GO) test -race ./...

icons:
	python3 scripts/make-icon.py

install: build
	install -Dm755 $(GO_BIN)/auricled            $(DESTDIR)$(BINDIR)/auricled
	install -Dm755 ui/auricle-bin          $(DESTDIR)$(BINDIR)/auricle
	install -d $(DESTDIR)$(SHAREDIR)/auricle/auricle_ui
	install -Dm644 ui/auricle_ui/*.py      -t $(DESTDIR)$(SHAREDIR)/auricle/auricle_ui
	install -Dm644 ui/auricle_ui/style.css -t $(DESTDIR)$(SHAREDIR)/auricle/auricle_ui
	for asset in ui/auricle_ui/products/*/*.png; do \
	    install -Dm644 "$$asset" "$(DESTDIR)$(SHAREDIR)/auricle/$${asset#ui/}"; \
	done
	mkdir -p build/gen
	sed "s|@BINDIR@|$(BINDIR)|" data/systemd/auricled.service > build/gen/auricled.service
	install -Dm644 build/gen/auricled.service $(DESTDIR)$(SYSTEMD_USER_DIR)/auricled.service
	sed "s|^Exec=auricle$$|Exec=$(BINDIR)/auricle|" data/$(APP_ID).desktop > build/gen/$(APP_ID).desktop
	install -Dm644 build/gen/$(APP_ID).desktop $(DESTDIR)$(SHAREDIR)/applications/$(APP_ID).desktop
	install -Dm755 scripts/apple-vendor-id.sh $(DESTDIR)$(SHAREDIR)/auricle/scripts/apple-vendor-id.sh
	install -Dm755 scripts/build-hrir-bank.py $(DESTDIR)$(SHAREDIR)/auricle/scripts/build-hrir-bank.py
	install -Dm755 scripts/build-graph.py     $(DESTDIR)$(SHAREDIR)/auricle/scripts/build-graph.py
	install -Dm755 scripts/spatial-demo.py    $(DESTDIR)$(SHAREDIR)/auricle/scripts/spatial-demo.py
	install -Dm644 data/icons/$(APP_ID).svg \
	    $(DESTDIR)$(SHAREDIR)/icons/hicolor/scalable/apps/$(APP_ID).svg
	for size in 48 64 128 256; do \
	    install -Dm644 data/icons/hicolor/$${size}x$${size}/apps/$(APP_ID).png \
	        $(DESTDIR)$(SHAREDIR)/icons/hicolor/$${size}x$${size}/apps/$(APP_ID).png; \
	done
ifeq ($(DESTDIR),)
	-update-desktop-database $(SHAREDIR)/applications 2>/dev/null
	-gtk-update-icon-cache -f $(SHAREDIR)/icons/hicolor 2>/dev/null
endif
	@echo ""
	@echo "Installed. Enable the background service with:  make enable"
	@echo "(or: systemctl --user daemon-reload && systemctl --user enable --now auricled)"

uninstall:
	rm -f  $(DESTDIR)$(BINDIR)/auricled $(DESTDIR)$(BINDIR)/auricle
	rm -rf $(DESTDIR)$(SHAREDIR)/auricle
	rm -f  $(DESTDIR)$(SYSTEMD_USER_DIR)/auricled.service
	rm -f  $(DESTDIR)$(SHAREDIR)/applications/$(APP_ID).desktop
	rm -f  $(DESTDIR)$(SHAREDIR)/icons/hicolor/scalable/apps/$(APP_ID).svg
	for size in 48 64 128 256; do \
	    rm -f $(DESTDIR)$(SHAREDIR)/icons/hicolor/$${size}x$${size}/apps/$(APP_ID).png; \
	done

enable:
	systemctl --user daemon-reload
	systemctl --user enable --now auricled.service
	systemctl --user --no-pager status auricled.service | head -5

disable:
	systemctl --user disable --now auricled.service

deb: build
	rm -rf build/deb
	$(MAKE) install PREFIX=/usr DESTDIR=build/deb
	install -d build/deb/DEBIAN
	sed -e "s/@VERSION@/$(VERSION)/" \
	    -e "s/^Architecture: .*/Architecture: $(GOARCH)/" \
	    packaging/debian-control > build/deb/DEBIAN/control
	dpkg-deb --build --root-owner-group build/deb \
	    build/auricle_$(VERSION)_$(GOARCH).deb

clean:
	rm -rf bin build

# Native by default. A cross-build requires a matching Rust target and sysroot.
.PHONY: desktop desktop-sim check-desktop install-v2 uninstall-v2 deb-v2 rpm-v2
CARGO ?= cargo
RUST_BIN = $(or $(CARGO_TARGET_DIR),desktop/target)/$(if $(RUST_TARGET),$(RUST_TARGET)/)release/auricle-desktop
ARCH = $(if $(filter amd64,$(GOARCH)),x86_64,$(if $(filter arm64,$(GOARCH)),aarch64,$(GOARCH)))

desktop:
	@test "$(RUST_TARGET)" = "$(ARCH)-unknown-linux-gnu" || \
	  { test -z "$(RUST_TARGET)" && test "$(GOARCH)" = "$(GOARCH_HOST)"; } || \
	  { echo "GOARCH and RUST_TARGET must describe the same architecture"; exit 1; }
	$(CARGO) build --manifest-path desktop/Cargo.toml --release --locked $(if $(RUST_TARGET),--target $(RUST_TARGET))
	CGO_ENABLED=0 GOARCH=$(GOARCH) $(GO) build -trimpath -ldflags "-s -w" -o $(GO_BIN)/auricle-agent ./cmd/auricle-agent
	mkdir -p build
	RUST_TARGET=$(RUST_TARGET) GO=$(GO) CARGO=$(CARGO) python3 scripts/third-party-notices.py > build/THIRD_PARTY.txt

desktop-sim:
	$(CARGO) build --manifest-path desktop/Cargo.toml --profile simulation --locked --features simulator

check-desktop:
	$(CARGO) fmt --manifest-path desktop/Cargo.toml --check
	$(CARGO) clippy --manifest-path desktop/Cargo.toml --locked --all-targets -- -D warnings
	$(CARGO) test --manifest-path desktop/Cargo.toml --locked
	$(CARGO) clippy --manifest-path desktop/Cargo.toml --locked --all-targets --features simulator -- -D warnings
	$(CARGO) test --manifest-path desktop/Cargo.toml --locked --features simulator

install-v2: desktop install
	install -Dm755 $(RUST_BIN) $(DESTDIR)$(BINDIR)/auricle-desktop
	install -Dm755 $(GO_BIN)/auricle-agent $(DESTDIR)$(BINDIR)/auricle-agent
	sed 's|^Exec=auricle-desktop|Exec=$(BINDIR)/auricle-desktop|' data/dev.auricle.Desktop.desktop > build/gen/dev.auricle.Desktop.desktop
	install -Dm644 build/gen/dev.auricle.Desktop.desktop $(DESTDIR)$(SHAREDIR)/applications/dev.auricle.Desktop.desktop
	sed 's|@BINDIR@|$(BINDIR)|' data/systemd/auricle-agent.service > build/gen/auricle-agent.service
	install -Dm644 build/gen/auricle-agent.service $(DESTDIR)$(SYSTEMD_USER_DIR)/auricle-agent.service
	install -Dm644 LICENSE $(DESTDIR)$(SHAREDIR)/licenses/auricle/LICENSE
	install -Dm644 build/THIRD_PARTY.txt $(DESTDIR)$(SHAREDIR)/licenses/auricle/THIRD_PARTY.txt
	install -Dm755 scripts/heart-rate-check.py $(DESTDIR)$(SHAREDIR)/auricle/scripts/heart-rate-check.py
ifeq ($(DESTDIR),)
	-update-desktop-database $(SHAREDIR)/applications 2>/dev/null
endif

uninstall-v2:
	rm -f $(DESTDIR)$(BINDIR)/auricle-desktop $(DESTDIR)$(BINDIR)/auricle-agent
	rm -f $(DESTDIR)$(SHAREDIR)/applications/dev.auricle.Desktop.desktop
	rm -f $(DESTDIR)$(SHAREDIR)/auricle/scripts/heart-rate-check.py $(DESTDIR)$(SYSTEMD_USER_DIR)/auricle-agent.service
	rm -f $(DESTDIR)$(SHAREDIR)/licenses/auricle/LICENSE $(DESTDIR)$(SHAREDIR)/licenses/auricle/THIRD_PARTY.txt

deb-v2:
	rm -rf build/deb-v2
	$(MAKE) install-v2 PREFIX=/usr DESTDIR=build/deb-v2
	install -d build/deb-v2/DEBIAN
	@glibc=$$(readelf --version-info $(RUST_BIN) | grep -o 'GLIBC_[0-9.]*' | sort -Vu | tail -1 | cut -d_ -f2); test -n "$$glibc" && \
	sed -e "s/@VERSION@/$(DEB_VERSION)/" -e "s/^Architecture: .*/Architecture: $(GOARCH)/" \
	    -e "s/^Depends: /Depends: libc6 (>= $$glibc), libvulkan1, libxkbcommon-x11-0, libxkbcommon0, libxcb1, libwayland-client0, /" \
	    -e 's/GTK4\/libadwaita control app./GPUI control app and a GTK fallback./' \
	    packaging/debian-control >build/deb-v2/DEBIAN/control
	dpkg-deb --build --root-owner-group build/deb-v2 build/auricle_$(DEB_VERSION)_$(GOARCH).deb

rpm-v2:
	rm -rf build/rpm-v2/stage
	$(MAKE) install-v2 PREFIX=/usr DESTDIR=build/rpm-v2/stage
	rpmbuild -bb --target $(ARCH) --define "_dbpath $(CURDIR)/build/rpm-v2/db" --define "_topdir $(CURDIR)/build/rpm-v2" packaging/auricle.spec

.PHONY: appimage
appimage: desktop
	scripts/build-appimage.sh $(RUST_BIN) $(ARCH)

.PHONY: packages site print-version
print-version:
	@echo $(VERSION)

packages: deb-v2
	scripts/build-packages.sh "$(VERSION)" "$(GOARCH)" "$(ARCH)"

site:
	python3 scripts/prepare-site.py "$(VERSION)"

.PHONY: check-omarchy
check-omarchy:
	node --test scripts/test-omarchy.cjs
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf -- "$$tmp"' EXIT; \
	  scripts/export-omarchy.sh "$$tmp/plugin"; \
	  omarchy plugin validate "$$tmp/plugin"; \
	  ln -s "$${OMARCHY_PATH:-/usr/share/omarchy}/shell" "$$tmp/qs"; \
	  /usr/lib/qt6/bin/qmllint --max-warnings 0 -I "$$tmp" -I /usr/lib/qt6/qml "$$tmp/plugin/"*.qml

.PHONY: studio
studio: desktop-sim
	$(or $(CARGO_TARGET_DIR),desktop/target)/simulation/auricle-desktop --studio $(if $(MODEL),--model $(MODEL)) $(if $(FINISH),--finish $(FINISH))
