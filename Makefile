.PHONY: build desktop run dist apk hap mobile docker clean fmt vet

# 版本号以 main.go 里的 var version 为准（与二进制 -version 一致），回退到 git tag
VERSION ?= $(shell sed -n 's/^var version = "\(.*\)"/\1/p' main.go 2>/dev/null | head -1)

build:
	VERSION=$(VERSION) ./scripts/build.sh

run: build
	./bin/mplay -open

desktop:
	./scripts/desktop.sh

dist:
	VERSION=$(VERSION) ./scripts/package.sh

apk:
	VERSION=$(VERSION) ./scripts/package-android.sh

hap:
	VERSION=$(VERSION) ./scripts/package-harmony.sh

# 手机端两个产物（APK + HAP），dist 保持不变，只追加到 dist/
mobile:
	VERSION=$(VERSION) ./scripts/package-android.sh
	VERSION=$(VERSION) ./scripts/package-harmony.sh

docker:
	docker build -f packaging/Dockerfile -t mplay:$(VERSION) .

fmt:
	gofmt -w $$(find . -name '*.go' -not -path './dist/*')

vet:
	go vet ./...

clean:
	rm -rf bin dist
