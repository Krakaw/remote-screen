.PHONY: local dist all

local:
	go build -o dist/ .

dist:
	./scripts/build.sh

all: local dist
