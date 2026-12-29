module github.com/solosw/AplaResearch/plugins/terminal

go 1.26.0

require (
	github.com/creack/pty v1.1.24
	github.com/solosw/AplaResearch/sdk v0.0.0
	golang.org/x/sys v0.51.0
)

require golang.org/x/image v0.47.0 // indirect

replace github.com/solosw/AplaResearch/sdk => ../../sdk
