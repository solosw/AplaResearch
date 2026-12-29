// Package pluginworker supervises plugin-owned sessions independent of an RPC connection.
package pluginworker

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

// Start runs another copy of the current executable. Its only stdout message is
// a bounded startup reply. Closing the caller's RPC pipes cannot terminate it.
func Start(env []string, input []byte, reply any, args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)
	detach(cmd)
	id := rand.Text()
	cmd.Env = append(env, "APLA_WORKSPACE="+os.Getenv("APLA_WORKSPACE"), "APLA_OWNER="+os.Getenv("APLA_OWNER"), "APLA_WORKER_ID="+id)
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = os.Stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer pipe.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	timeout := time.AfterFunc(6*time.Second, func() { pipe.Close() })
	err = json.NewDecoder(io.LimitReader(pipe, 8192)).Decode(reply)
	if !timeout.Stop() || err != nil {
		cmd.Process.Kill()
		if e := cmd.Wait(); e != nil {
			recordCrash(dir, id, e)
		}
		return errors.New("插件会话进程未能启动，请检查插件日志")
	}
	// The caller may be recycled before its workers. Each worker also publishes
	// its own exit record, and List detects crashes after the caller has gone.
	go func() {
		if err := cmd.Wait(); err != nil {
			recordCrash(dir, id, err)
		}
	}()
	return nil
}

// Ready hands the startup pipe back to the launcher before serving requests.
func Ready(reply any) error {
	defer os.Stdout.Close()
	return json.NewEncoder(os.Stdout).Encode(reply)
}
