.PHONY: build run test vet

build:
	mkdir -p bin
	go build -buildvcs=false -o bin/kindlewall ./cmd/kindlewall

run:
	go run -buildvcs=false ./cmd/kindlewall serve

test:
	go test -buildvcs=false ./...

vet:
	go vet -buildvcs=false ./...
