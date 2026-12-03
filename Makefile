.PHONY: build test e2e rehearse run demo clean dist install android android-test android-release android-install

# Git description baked into the binary as the build id (see `burrow -version`);
# the semantic version itself lives in main.go.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  = -X main.build=$(VERSION)

# A scratch database for `make run` / `make demo` (its name must end in _dev).
DEV_DB ?= postgres:///burrow_dev?host=/var/run/postgresql
# Where `make run` keeps what a server keeps under /etc/burrow and /var/lib/burrow
# (git ignores it). Put an app's <name>.conf in dev/apps.d to have it behind the portal.
DEV_DIR ?= dev

build:
	go build -ldflags "$(LDFLAGS)" -o burrow .

# Database tests need BURROW_TEST_DATABASE_URL (see testdb); they skip without it.
test:
	go vet ./... && go test ./...

# In Chromium and in Firefox, each against a portal of its own. Needs
# BURROW_E2E_DATABASE_URL (see e2e/playwright.config.js); one browser only:
# cd e2e && npx playwright test --project=firefox
e2e:
	cd e2e && (test -d node_modules || npm install) && npx playwright test

# The installers, the updater and the uninstaller, run as root in a throwaway
# namespace (no root needed, nothing on this machine is touched; see
# deploy/rehearse/rehearse.sh for what it needs).
rehearse:
	deploy/rehearse/portal.sh

# Run against the dev database on https://127.0.0.1:8443 (a self-signed
# certificate in dev/tls), serving the pages straight from static/ so edits
# show on reload. No root, no port 80, no updater: an update asked for under
# Updates just waits.
run: build
	mkdir -p $(DEV_DIR)/apps.d $(DEV_DIR)/update/requests $(DEV_DIR)/update/status $(DEV_DIR)/update/log
	./burrow -addr 127.0.0.1:8443 -http-addr off -db "$(DEV_DB)" -static static \
		-tls-dir $(DEV_DIR)/tls -backup-dir $(DEV_DIR)/backups \
		-apps-dir $(DEV_DIR)/apps.d -conf $(DEV_DIR)/burrow.conf -update-dir $(DEV_DIR)/update

# Wipe the dev database's Core schema and add made-up users: Alex (an admin,
# password "alex"), Jordan (no password yet) and Joint (virtual). Apps that
# keep their own schema in the same database lose their links to the users.
demo:
	go run ./cmd/devtool reset "$(DEV_DB)" && go run ./cmd/devtool demo "$(DEV_DB)"

# Static linux/amd64 binary for deployment (pure Go, no cgo: runs on any x86-64 Linux, including Debian 13).
dist:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w $(LDFLAGS)" -o dist/burrow .
	@echo "built dist/burrow ($(VERSION))"

# Install as a systemd service on this machine (needs root). Builds the binary
# if Go is available; otherwise pass a prebuilt one: make install BIN=dist/burrow
install:
	./deploy/install.sh $(BIN)

# Burrow for Android (android/): where the phone signs in for the suite's
# Android apps. Needs a JDK and the Android SDK, see android/README.md.
# Non-login shells may not have sourced /etc/profile.d/android.sh, so fall
# back to the standard location.
export ANDROID_HOME ?= /opt/android-sdk

android:
	cd android && ./gradlew :app:assembleDebug
	@echo "built android/app/build/outputs/apk/debug/app-debug.apk"

android-test:
	cd android && ./gradlew :app:testDebugUnitTest

# Signed release APK (android/keystore.properties must exist) copied to dist/.
# assembleRelease ends by checking that the APK does not mention Google Play Services.
android-release:
	cd android && ./gradlew :app:assembleRelease
	mkdir -p dist
	cp android/app/build/outputs/apk/release/app-release.apk dist/burrow-android-$(VERSION).apk
	@echo "built dist/burrow-android-$(VERSION).apk"

# Install the debug build on the phone on adb.
android-install:
	cd android && ./gradlew :app:installDebug

clean:
	rm -f burrow
	rm -rf dist
