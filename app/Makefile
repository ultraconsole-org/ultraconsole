VERSION ?= 1.0.0
BUILD   ?= 0
COMMIT  ?= $(shell git rev-parse HEAD 2>/dev/null)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
UI      := ../design/components
OUT     := dist/ultraconsole
# Sin -s -w: con símbolos, los motores antivirus por ML dan menos falsos positivos con binarios de Go.
LDFLAGS := -X main.version=$(VERSION) -X main.build=$(BUILD) -X main.commit=$(COMMIT) -X main.date=$(DATE)

.PHONY: build ui go release go-release clean

# Binario completo: interfaz compilada con Vite dentro del ejecutable.
build: ui go

ui:
	cd $(UI) && npm ci && npm run build
	rm -rf internal/web/dist && cp -r $(UI)/dist internal/web/dist

go:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(OUT) ./cmd/ultraconsole

# Las dos arquitecturas, para publicar: el panel guarda la otra para dársela a los agentes.
release: ui
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ultraconsole-linux-amd64 ./cmd/ultraconsole
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ultraconsole-linux-arm64 ./cmd/ultraconsole

# Solo Go (la interfaz ya está en internal/web/dist): lo usa GitHub Actions.
go-release:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ultraconsole-linux-amd64 ./cmd/ultraconsole
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/ultraconsole-linux-arm64 ./cmd/ultraconsole

clean:
	rm -rf dist
