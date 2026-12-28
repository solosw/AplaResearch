# Run the packager on the host even when cross-compiling.
unexport GOOS GOARCH
TARGET := $(if $(GOOS),-goos $(GOOS)) $(if $(GOARCH),-goarch $(GOARCH))

.PHONY: app core desktop servers plugins files acp terminal test
app core desktop:
	go run ./packaging $@ $(TARGET)

plugins files acp terminal servers:
	go run ./packaging $@

test:
	go test ./...
