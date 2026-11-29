BINARY := compound-activity-sensor

build:
	swiftc -O -o $(BINARY) main.swift ActivitySpool.swift

test:
	@fixture=$$(mktemp -d); trap 'rm -rf "$$fixture"' EXIT; \
	swiftc -o "$$fixture/activity-spool-test" ActivitySpool.swift tests/main.swift && \
	"$$fixture/activity-spool-test"

clean:
	rm -f $(BINARY)

.PHONY: build test clean
