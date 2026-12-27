# flag_letters returns the letters i, n and t that the words of -$(MAKEFLAGS)
# ($2) hold as flags, for the make version $1. Long options and variables are
# not flag letters. make 3 writes a long option that has no letter before the
# letters, as in " --no-print-directory -n", and holds only switches while it
# reads the makefile, so every word is read. make 4 writes the letters first, and
# a later word can be -I<dir> or -l<n>, so only the first word is read.
flag_words = $(foreach word,$(filter-out --%,$(if $(filter 3.%,$(1)),$(2),$(firstword $(2)))),$(if $(findstring =,$(word)),,$(word)))
flag_letters = $(strip $(foreach letter,i n t,$(findstring $(letter),$(call flag_words,$(1),$(2)))))

# GOFLAGS from the environment, or from go env -w, could change what the checks
# run: -n runs nothing, -exec=true passes every test and -tags=live starts real
# programs. Only -buildvcs is kept. -mod=readonly is the go command's default,
# and keeps GOFLAGS from being empty, which would let go env -w's value apply.
# make install alone keeps the user's flags (ENG-1).
ifneq ($(filter-out install,$(or $(MAKECMDGOALS),install)),)
# -i ignores a failed command, and -n and -t run none, so each would let a check
# pass with a fault.
ifneq ($(call flag_letters,$(MAKE_VERSION),-$(MAKEFLAGS)),)
$(error make runs no check with -i, -n or -t, from the command line or MAKEFLAGS)
endif

override GOFLAGS := -mod=readonly $(filter -buildvcs=%,$(GOFLAGS))
export GOFLAGS
endif

GOLANGCI := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

# The platform that make check builds and vets but cannot test (ENG-12).
OTHER_OS := $(if $(filter darwin,$(shell GOFLAGS=-mod=readonly go env GOOS)),linux,darwin)

# Results go in .build, which git ignores, so make check changes no tracked file.
BUILD := .build

.PHONY: install check check-live accept checks fmt-check lint vet cross names test

ACCEPT := go run ./internal/conventions/cmd/accept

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
	@$(MAKE) --no-print-directory names
	@$(MAKE) --no-print-directory test

fmt-check:
	$(GOLANGCI) fmt --diff

# The build with the live tag has files that the other one leaves out, and the
# reverse, so each is linted and vetted.
lint:
	$(GOLANGCI) run ./...
	$(GOLANGCI) run --build-tags=live ./...

vet:
	go vet ./...
	go vet -tags=live ./...

cross:
	GOOS=$(OTHER_OS) go build -o /dev/null ./...
	GOOS=$(OTHER_OS) go vet ./...
	GOOS=$(OTHER_OS) go vet -tags=live ./...

# Fails when a test or a line of evidence names a criterion that the documents
# do not have (ENG-19).
names:
	$(ACCEPT) names

# -count=1 turns off the test cache, which does not see files that a child
# process reads, such as this Makefile. The results are written to a file of
# this run's own and then renamed, so two runs at once never share a file. Its
# first line is a hash of the source, taken before the tests run (ENG-19).
test:
	@mkdir -p $(BUILD)
	@results=$$(mktemp $(BUILD)/check.XXXXXX) || exit 1; \
	$(ACCEPT) hash > $$results || exit 1; \
	echo "go test -race -count=1 -short=false -run= -skip= -list= -tags= -json ./..."; \
	go test -race -count=1 -short=false -run= -skip= -list= -tags= -json ./... >> $$results; status=$$?; \
	go run ./internal/conventions/cmd/report $$results || status=1; \
	mv $$results $(BUILD)/check.json || status=1; \
	exit $$status

# Runs the tests that need an installed program or a paid service (ENG-19). Each
# program has a results file of its own, so LIVE=<program> replaces no other's.
# A LIVE in the environment is an error: to ignore it would run every program's
# tests, and some of those cost money.
check-live:
	$(if $(filter environment,$(origin LIVE)),$(error LIVE is set in the environment: write make check-live LIVE=$(LIVE) instead))
	@mkdir -p $(BUILD)
	@programs=$$($(ACCEPT) programs "$(LIVE)") || exit 1; status=0; \
	for entry in $$programs; do \
		program=$${entry%%:*}; pattern=$${entry#*:}; \
		results=$$(mktemp $(BUILD)/live.XXXXXX) || exit 1; \
		$(ACCEPT) hash > $$results || exit 1; \
		echo "go test -tags=live -race -count=1 -short=false -skip= -list= -json -run '$$pattern' ./..."; \
		go test -tags=live -race -count=1 -short=false -skip= -list= -json -run "$$pattern" ./... >> $$results || status=1; \
		go run ./internal/conventions/cmd/report $$results || status=1; \
		mv $$results $(BUILD)/live-$$program.json || status=1; \
	done; \
	exit $$status

# Fails and names each criterion that nothing proves. ONLY=<file> limits it to
# the criteria in the file. It reads the results that make check and make
# check-live wrote, and runs no test. An ONLY in the environment is not taken,
# since it would narrow the check without being asked for.
accept:
	@$(ACCEPT) check $(if $(findstring command line,$(origin ONLY)),-only "$(ONLY)")
