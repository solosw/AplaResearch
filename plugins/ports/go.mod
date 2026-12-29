module github.com/solosw/AplaResearch/plugins/ports

go 1.26.0

require (
	github.com/hashicorp/yamux v0.1.2
	github.com/solosw/AplaResearch/sdk v0.0.0
)

require (
	golang.org/x/image v0.47.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace github.com/solosw/AplaResearch/sdk => ../../sdk
