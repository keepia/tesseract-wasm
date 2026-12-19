# Local convenience targets. CI runs the same commands.

OUT ?= out

.PHONY: wasm verify test vet fmt measure

# Build into $(OUT)/ and copy the results into the package.
wasm:
	scripts/build.sh $(OUT)
	cp $(OUT)/tesseract.wasm $(OUT)/deu.traineddata $(OUT)/eng.traineddata .

# Rebuild from scratch and compare with the committed files byte for byte.
verify:
	NO_CACHE=1 scripts/build.sh $(OUT)
	cmp tesseract.wasm $(OUT)/tesseract.wasm
	cmp deu.traineddata $(OUT)/deu.traineddata
	cmp eng.traineddata $(OUT)/eng.traineddata

test:
	go test ./...

vet:
	go vet ./...

fmt:
	@test -z "$$(gofmt -l .)" || (gofmt -l .; exit 1)

# Prints the figures of docs/measurements.md (wall clock; asserts nothing).
measure:
	TESSERACT_WASM_MEASURE=1 GOMAXPROCS=1 go test -run TestMeasure -v -count=1 .
	TESSERACT_WASM_MEASURE=1 GOMAXPROCS=2 go test -run TestMeasure -v -count=1 .
