.PHONY: test
test:
	go test -race -count=1 ./...
	go test -count=1 -run 'TestHandleAllocs' .

.PHONY: lint
lint:
	golangci-lint run ./...

.PHONY: lint-fix
lint-fix:
	golangci-lint run --fix ./...

.PHONY: coverage
coverage:
	go test -race -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -func coverage.out | tail -n 1
