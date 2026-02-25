#
# Author: Markus Stenberg <fingon@iki.fi>
#
# Copyright (c) 2026 Markus Stenberg
#
# Created:       Mon Feb 23 09:02:07 2026 mstenber
# Last modified: Wed Feb 25 09:03:59 2026 mstenber
# Edit time:     0 min
#
#

install: test
	go install ./cmd/filemirror

test:
	go test ./...

lint:
	go tool golangci-lint run

# Semi-convenience - can be used to bump tools
install-tools:
	go get -tool github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest

# This should be run as root to get container working
dep-debian-13:
	# prek needs git
	apt-get install -y git golang pipx
	pipx install uv
	pipx ensurepath
	bash -c 'source ~/.bashrc && uv tool install prek'

