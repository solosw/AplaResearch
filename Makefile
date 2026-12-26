# Run the packager on the host even when cross-compiling.
unexport GOOS GOARCH
TARGET := $(if $(GOOS),-goos $(GOOS)) $(if $(GOARCH),-goarch $(GOARCH))

.PHONY: app core example test
app core:
	go run ./packaging $@ $(TARGET)

example:
	go run ./packaging example

test:
	go test ./...
