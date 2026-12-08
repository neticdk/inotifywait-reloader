.PHONY: build test lint snapshot scan

build:
	go build -trimpath -o inotifywait-reloader .

test:
	go test -race ./...

lint:
	golangci-lint run ./...

# Builds the release archives and the image without publishing them.
snapshot:
	goreleaser release --snapshot --clean

# Scans the image that make snapshot built.
scan:
	images=$$(jq -er '.[] | select(.type == "Docker Manifest") | .name | sub("^index.docker.io/library/"; "")' dist/artifacts.json) && \
	for image in $$images; do \
		trivy image --exit-code 1 --ignore-unfixed --scanners vuln "$$image" || exit 1; \
	done
