//go:build ignore

// From plugins/terminal, run go run update_assets.go to refresh the checked-in
// browser bundles. Update build.json's SHA-256 pins when changing versions.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if err := packageXterm("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Pin the registry's SHA-512 digests and extract only the browser bundles.
// The installed plugin needs neither a Node runtime nor a network connection.
func packageXterm(dir string) error {
	client := http.Client{Timeout: time.Minute}
	for _, pkg := range []struct {
		name, version, integrity string
	}{
		{"xterm", "5.5.0", "hqJHYaQb5OptNunnyAnkHyM8aCjZ1MEIDTQu1iIbbTD/xops91NB5yq1ZK/dC2JDbVWtF23zUtl9JE2NqwT87A=="},
		{"addon-fit", "0.10.0", "UFYkDm4HUahf2lnEyHvio51TNGiLK66mqP2JoATy7hRZeXaGMRDr00JiSF7m63vR5WKATF605yEggJKsw0JpMQ=="},
	} {
		url := fmt.Sprintf("https://registry.npmjs.org/@xterm/%s/-/%s-%s.tgz", pkg.name, pkg.name, pkg.version)
		res, err := client.Get(url)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		res.Body.Close()
		if err != nil {
			return err
		}
		digest := sha512.Sum512(data)
		if res.StatusCode != 200 || base64.StdEncoding.EncodeToString(digest[:]) != pkg.integrity {
			return fmt.Errorf("invalid @xterm/%s archive (%s)", pkg.name, res.Status)
		}
		if err := unpackXterm(dir, pkg.name, data); err != nil {
			return err
		}
	}
	return nil
}

func unpackXterm(dir, name string, data []byte) error {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var js, license, css []byte
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		switch h.Name {
		case "package/lib/" + name + ".js":
			js, err = io.ReadAll(tr)
		case "package/LICENSE":
			license, err = io.ReadAll(tr)
		case "package/css/xterm.css":
			css, err = io.ReadAll(tr)
		}
		if err != nil {
			return err
		}
	}
	if len(js) == 0 || len(license) == 0 || name == "xterm" && len(css) == 0 {
		return fmt.Errorf("incomplete @xterm/%s package", name)
	}
	if len(css) != 0 {
		if err := os.WriteFile(filepath.Join(dir, "xterm.css"), css, 0644); err != nil {
			return err
		}
	}
	// Keep the MIT notices with the scripts, including single-target SSH exports.
	bundle := fmt.Sprintf("/*!\n%s\n*/\n%s\n", license, js)
	return os.WriteFile(filepath.Join(dir, name+".js"), []byte(bundle), 0644)
}
