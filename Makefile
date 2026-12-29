# Run the packager on the host even when cross-compiling.
unexport GOOS GOARCH
TARGET := $(if $(GOOS),-goos $(GOOS)) $(if $(GOARCH),-goarch $(GOARCH))

.PHONY: app core desktop servers plugins test test-plugins vet FORCE
app core desktop:
	go run ./packaging $@ $(TARGET)

plugins servers:
	go run ./packaging $@

# Only plugin source directories with a manifest can supply a shorthand goal.
%: plugins/%/plugin.json FORCE
	go run ./packaging plugin '$(subst ','"'"',$*)'

test: test-plugins
	GOWORK=off go test $(TESTFLAGS) ./...

test-plugins vet:
	@set -e; export GOWORK=off; \
	for dir in $(if $(filter vet,$@),.) sdk plugins/*; do \
		case "$$dir" in plugins/*) test -f "$$dir/plugin.json" || continue ;; esac; \
		test -f "$$dir/go.mod" || { echo "missing $$dir/go.mod" >&2; exit 1; }; \
		go -C "$$dir" $(if $(filter vet,$@),vet,test $(TESTFLAGS)) ./...; \
	done
