.PHONY: browser-test image test lint docs docs-dev go-test agent-test agent-image i18n-tools i18n-extract i18n-check i18n-pseudo

ACORN_VERSION = 8.18.0

test:
	pytest -q

lint:
	ruff check tests scripts contract

browser-test:
	scripts/browser/run.sh $(IMAGE)

docs:
	npm run docs:build

docs-dev:
	npm run docs:dev

go-test:
	go vet ./cmd/... ./internal/... ./scripts/... && go test ./cmd/... ./internal/... ./scripts/...

agent-test:
	go vet ./cmd/tma ./internal/agentrole && go test ./cmd/tma ./internal/agentrole

image:
	docker build -t traefik-manager:local .
	python3 -I scripts/check-image.py traefik-manager:local --start

agent-image:
	docker build -f Dockerfile.agent -t traefik-manager-agent:local .
	python3 -I scripts/check-agent-image.py traefik-manager-agent:local --start

i18n-tools:
	npm install --prefix scripts/i18n --no-save --ignore-scripts --no-audit --no-fund acorn@$(ACORN_VERSION)

i18n-extract:
	python scripts/i18n/extract.py

i18n-check:
	python scripts/i18n/check.py --require-tools

i18n-pseudo:
	python scripts/i18n/pseudo.py $(or $(OUT),/tmp/tm-pseudo-locale)
