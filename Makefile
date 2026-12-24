SHELL := /usr/bin/env bash

test-examples:
	go build ./examples/...

test-package:
	go test -v -coverprofile=coverage.out -covermode=atomic .

test: test-package test-examples

api-coverage:
	go test -v -count=1 -timeout 60s -tags apicoverage -run '^TestAPICoverage$$' .

update-api-coverage:
	go test -v -count=1 -timeout 60s -tags apicoverage -run '^TestAPICoverage$$' . -update

release:
	#$(MAKE) build
	$(MAKE) test
	git diff --quiet HEAD || (echo "--> Please first commit your work" && false)
	./scripts/bump.sh ./version.go $(bump)
	git commit ./version.go -m "Release $$(./scripts/bump.sh ./version.go)"
	git tag $$(./scripts/bump.sh ./version.go)
	git push --tags || true

.PHONY: \
	api-coverage \
	release \
	test \
	test-package \
	test-examples \
	update-api-coverage
