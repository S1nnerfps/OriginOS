.PHONY: build run test smoke verify
build:
	python3 scripts/build.py
run: build
	bash scripts/run.sh
test:
	bash scripts/test.sh
smoke:
	bash -c 'source scripts/env.sh && python3 scripts/smoke.py'
verify: build test smoke
