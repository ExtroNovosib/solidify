.PHONY: solidlint solidlint-report
SOLIDLINT ?= solidlint
solidlint:
	$(SOLIDLINT) check ./...

solidlint-report:
	$(SOLIDLINT) check -fail=false -format=sarif ./... > solidlint.sarif
