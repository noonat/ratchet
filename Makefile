GOLANGCI := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

# The platform that make check builds and vets but cannot test (ENG-12).
OTHER_OS := $(if $(filter darwin,$(shell go env GOOS)),linux,darwin)

# Results go in .build, which git ignores, so make check changes no tracked file.
BUILD := .build

.PHONY: install check checks fmt-check lint vet cross test

install:
	go install .

# check runs the other targets in a second make, so that it can print the time
# taken whether they pass or fail.
check:
	@start=$$(date +%s); \
	$(MAKE) --no-print-directory checks; status=$$?; \
	echo "make check took $$(($$(date +%s) - start))s"; \
	exit $$status

# The targets are recipe lines, not prerequisites, so that make -j keeps their
# order.
checks:
	@$(MAKE) --no-print-directory fmt-check
	@$(MAKE) --no-print-directory lint
	@$(MAKE) --no-print-directory vet
	@$(MAKE) --no-print-directory cross
	@$(MAKE) --no-print-directory test

fmt-check:
	$(GOLANGCI) fmt --diff

lint:
	$(GOLANGCI) run ./...

vet:
	go vet ./...

cross:
	GOOS=$(OTHER_OS) go build -o /dev/null ./...
	GOOS=$(OTHER_OS) go vet ./...

# -count=1 turns off the test cache, which does not see files that a child
# process reads, such as this Makefile. The results are written to a file of
# this run's own and then renamed, so two runs at once never share a file.
test:
	@mkdir -p $(BUILD)
	@results=$$(mktemp $(BUILD)/check.XXXXXX) || exit 1; \
	echo "go test -race -count=1 -json ./..."; \
	go test -race -count=1 -json ./... > $$results; status=$$?; \
	go run ./internal/conventions/report $$results || status=1; \
	mv $$results $(BUILD)/check.json || status=1; \
	exit $$status
