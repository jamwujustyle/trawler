# Runs Go in Docker, so the host needs only Docker. With Go 1.27 installed,
# `go test ./...` and `go run ./cmd/trawler preview` work directly too.
GO_IMAGE ?= golang:alpine
CACHE ?= $(HOME)/.cache/trawler-go
GO = mkdir -p $(CACHE) && docker run --rm -u $$(id -u):$$(id -g) \
	-v $(CURDIR):/src -w /src -v $(CACHE):/cache \
	-e GOCACHE=/cache/build -e GOMODCACHE=/cache/mod -e HOME=/tmp -e CGO_ENABLED=0 \
	-e TRAWLER_PROFILE -e TRAWLER_VERBOSE -e DATABASE_URL -e TELEGRAM_BOT_TOKEN -e TELEGRAM_CHAT_ID \
	$(GO_IMAGE) go

.PHONY: test vet preview rejects chat-id run tidy

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

preview:
	$(GO) run ./cmd/trawler preview $(ARGS)

rejects:
	$(GO) run ./cmd/trawler preview -rejects $(ARGS)

chat-id:
	$(GO) run ./cmd/trawler chat-id

run:
	$(GO) run ./cmd/trawler run

tidy:
	$(GO) mod tidy
