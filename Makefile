.PHONY: build release release-assets local-checks test race check skill-check web-build web-check screenshots

VERSION ?= dev

# The lint tools have fixed versions in tools/go.mod, apart from the modules of bbflow.
LINT = go tool -modfile=tools/go.mod

build: web-build
	CGO_ENABLED=0 go build -trimpath -o bin/bbflow ./cmd/bbflow
	CGO_ENABLED=0 go build -trimpath -o bin/bbflow-demo ./cmd/bbflow-demo

release: web-build
	CGO_ENABLED=0 go build -trimpath -ldflags '-X main.instanceDirName=.bbflow -X main.version=$(VERSION)' -o bin/release/bbflow ./cmd/bbflow

release-assets: web-build
	sh scripts/package-release.sh '$(VERSION)'

# web-check regenerates files that the Go checks read.
local-checks:
	@export GOFLAGS=-count=1 CI=true; \
	status=0; \
	$(MAKE) -k -j4 test race check skill-check || status=1; \
	$(MAKE) web-check || status=1; \
	exit $$status

test: web-build
	CGO_ENABLED=0 go test ./...

# The race detector does not instrument the Go translation of SQLite. make test runs
# TestScreenshots, so make race skips it.
race: web-build
	go test -race -gcflags='github.com/ncruces/go-sqlite3-wasm/...=-race=false' -skip '^TestScreenshots$$' ./...

check: web-build
	go vet ./...
	$(LINT) staticcheck ./...
	$(LINT) exhaustive -d ./...
	$(LINT) nilaway -include-pkgs=bbflow -test=false ./...
	@if grep -nE '^[[:space:]]*go ' internal/server/*.go internal/runtime/*.go | grep -v '_test\.go:'; then echo 'Start each goroutine of the server process with guard.Go. See "Panics" in docs/notes/architecture.md.'; exit 1; fi
	@for limit in AGENTS.md:4000 docs/SPEC.md:30000; do \
		file=$${limit%%:*}; max=$${limit##*:}; size=$$(($$(wc -c < "$$file"))); \
		if [ "$$size" -gt "$$max" ]; then echo "$$file has $$size bytes. The limit is $$max bytes. Move a detail to docs/notes/ or remove text."; exit 1; fi; \
	done
	for script in internal/install/install.sh scripts/package-release.sh scripts/smoke-release.sh .agents/skills/review-loop/scripts/wait-for-pr.sh .agents/skills/review-loop/scripts/wait-for-pr.test.sh cmd/bbflow-demo/demo-agent.sh; do sh -n "$$script" || exit 1; done

skill-check:
	sh .agents/skills/review-loop/scripts/wait-for-pr.test.sh

screenshots: build
	node scripts/screenshots.mjs

web-build:
	npm --prefix web run build

web-check:
	npm --prefix web test
