VERSION := 0.2.1
APP := dist/Seam.app
MACOS := 14.0

export MACOSX_DEPLOYMENT_TARGET := $(MACOS)
export CGO_CFLAGS := -O2 -g -mmacosx-version-min=$(MACOS)
export CGO_LDFLAGS := -mmacosx-version-min=$(MACOS)

.PHONY: all mac windows test icons clean
all: mac windows

mac:
	mkdir -p build $(APP)/Contents/MacOS $(APP)/Contents/Resources
	CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -buildmode=c-archive -o build/libseam.a ./cmd/seam-mac
	swiftc -O -parse-as-library -swift-version 6 -default-isolation MainActor -warnings-as-errors \
		-target arm64-apple-macos$(MACOS) -import-objc-header app/Bridge.h -I build -I cmd/seam-mac \
		-file-prefix-map $(CURDIR)=. app/*.swift build/libseam.a \
		-framework Cocoa -framework Carbon -framework IOKit -framework SystemConfiguration \
		-framework ServiceManagement -lresolv -Xlinker -S -o $(APP)/Contents/MacOS/Seam
	sed 's/@VERSION@/$(VERSION)/' packaging/Info.plist > $(APP)/Contents/Info.plist
	cp packaging/Seam.icns $(APP)/Contents/Resources/Seam.icns
	codesign --force --sign - --identifier local.seam $(APP)

windows:
	mkdir -p dist
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H=windowsgui -X main.version=$(VERSION)" -o dist/seam.exe ./cmd/seam-win

test:
	go vet ./cmd/seam-mac ./cmd/seam-sim ./internal/...
	GOOS=windows go vet ./cmd/seam-win ./internal/...
	go test -race ./internal/... ./cmd/seam-mac

# Only needed after changing packaging/icon.swift; the results are committed.
icons:
	mkdir -p build/icons
	swift packaging/icon.swift build/icons
	iconutil -c icns build/icons/Seam.iconset -o packaging/Seam.icns
	cp packaging/windows/winres.json build/icons/
	go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --in build/icons/winres.json --out cmd/seam-win/rsrc \
		--product-version $(VERSION).0 --file-version $(VERSION).0

clean:
	rm -rf build dist
