.DEFAULT_GOAL := build

PNPM ?= pnpm
GO ?= go
CACHE := $(CURDIR)/.agent-tmp/provider-balance-build
LOCAL_ENV := TMPDIR="$(CACHE)/tmp" XDG_CACHE_HOME="$(CACHE)/xdg" XDG_CONFIG_HOME="$(CACHE)/config" XDG_DATA_HOME="$(CACHE)/data" XDG_STATE_HOME="$(CACHE)/state"
WEB_ENV := $(LOCAL_ENV) npm_config_cache="$(CACHE)/npm" COREPACK_HOME="$(CACHE)/corepack" PNPM_HOME="$(CACHE)/pnpm"
GO_ENV := $(LOCAL_ENV) GOTOOLCHAIN=local GOPATH="$(CACHE)/gopath" GOCACHE="$(CACHE)/go" GOMODCACHE="$(CACHE)/gomod"
LIB := dist/cpa-provider-balance.so

.PHONY: deps web build test test-go test-web

deps:
	mkdir -p "$(CACHE)/tmp"
	cd web && $(WEB_ENV) node scripts/prepare-vben.mjs
	cd web && $(WEB_ENV) $(PNPM) install --frozen-lockfile --ignore-scripts --store-dir "$(CACHE)/store"

web: deps
	cd web && $(WEB_ENV) $(PNPM) run build

build: web
	mkdir -p dist
	CGO_ENABLED=1 $(GO_ENV) $(GO) build -trimpath -buildmode=c-shared -o $(LIB) ./plugin

test-go:
	mkdir -p "$(CACHE)/tmp"
	$(GO_ENV) $(GO) test -race ./internal/balance

test-web: deps
	cd web && $(WEB_ENV) $(PNPM) run test
	cd web && $(WEB_ENV) $(PNPM) run typecheck

test: test-go test-web
