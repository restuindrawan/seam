APP := dist/Seam.app
export MACOSX_DEPLOYMENT_TARGET := 13.0
export CGO_CFLAGS := -O2 -g -mmacosx-version-min=13.0
export CGO_LDFLAGS := -mmacosx-version-min=13.0

.PHONY: all mac windows test clean
all: mac windows

mac:
	mkdir -p $(APP)/Contents/MacOS
	cp packaging/Info.plist $(APP)/Contents/Info.plist
	CGO_ENABLED=1 go build -trimpath -ldflags "-s -w" -o $(APP)/Contents/MacOS/Seam ./cmd/seam-mac
	codesign --force --sign - --identifier local.seam $(APP)

windows:
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/seam.exe ./cmd/seam-win

test:
	go vet ./cmd/seam-mac ./cmd/seam-dry ./internal/...
	GOOS=windows go vet ./cmd/seam-win ./internal/...
	go test -race ./internal/... ./cmd/seam-mac

clean:
	rm -rf dist
